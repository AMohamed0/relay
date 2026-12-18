package codex

import (
	"encoding/json"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
)

// The answers an approval takes. Each stands for one decision Codex offers.
const (
	optionAllow  = "allow"
	optionAlways = "always"
	optionAmend  = "amend"
	optionHost   = "allowhost"
	optionBlock  = "blockhost"
	optionStrict = "strict"
	optionDeny   = "deny"
	optionCancel = "cancel"
)

// offer is one decision Codex takes for an approval, as it listed it: a
// word, or a decision that also changes what Codex asks about in future.
type offer struct {
	word   string
	raw    json.RawMessage
	prefix []string
	host   string
}

func offered(raw json.RawMessage) offer {
	o := offer{raw: raw}
	if json.Unmarshal(raw, &o.word) == nil {
		return o
	}
	var changing struct {
		Commands *struct {
			Prefix []string `json:"execpolicy_amendment"`
		} `json:"acceptWithExecpolicyAmendment"`
		Network *struct {
			Rule struct{ Host, Action string } `json:"network_policy_amendment"`
		} `json:"applyNetworkPolicyAmendment"`
	}
	_ = json.Unmarshal(raw, &changing)
	switch {
	case changing.Commands != nil:
		o.word, o.prefix = "acceptWithExecpolicyAmendment", changing.Commands.Prefix
	case changing.Network != nil:
		o.word, o.host = "network:"+changing.Network.Rule.Action, changing.Network.Rule.Host
	}
	return o
}

// usual are the decisions Codex's terminal shows when a request lists none.
var usual = map[string][]string{
	"command": {"accept", "acceptForSession", "decline", "cancel"},
	"file":    {"accept", "acceptForSession", "cancel"},
}

// choices builds the answers to a command, a network request or an edit in
// the order Codex listed its decisions and in the words of its terminal.
// kind is command, network or file, and more says the command needs more
// access than the sandbox gives. It returns each answer's decision as Codex
// gave it, which is what goes back when the person picks that answer.
func choices(kind string, more bool, listed []json.RawMessage) ([]chat.Option, map[string]json.RawMessage) {
	if len(listed) == 0 {
		base := kind
		if kind == "network" {
			base = "command"
		}
		for _, word := range usual[base] {
			raw, _ := json.Marshal(word)
			listed = append(listed, raw)
		}
	}
	var options []chat.Option
	wire := map[string]json.RawMessage{}
	add := func(id, label, style string, raw json.RawMessage, key string) {
		if _, taken := wire[id]; taken {
			return
		}
		options, wire[id] = append(options, chat.Option{ID: id, Label: label, Style: style, Key: key}), raw
	}
	for _, raw := range listed {
		switch o := offered(raw); o.word {
		case "accept":
			label := "Yes, proceed"
			if kind == "network" {
				label = "Yes, just this once"
			}
			add(optionAllow, label, chat.StyleAllow, raw, "y")
		case "acceptForSession":
			label := "Yes, and don't ask again for this command in this session"
			switch {
			case kind == "network":
				label = "Yes, and allow this host for this conversation"
			case kind == "file":
				label = "Yes, and don't ask again for these files"
			case more:
				label = "Yes, and allow these permissions for this session"
			}
			add(optionAlways, label, chat.StyleAlways, raw, "a")
		case "acceptWithExecpolicyAmendment":
			// The terminal leaves this answer out when the prefix would not fit on a line.
			if prefix := strings.Join(o.prefix, " "); prefix != "" && !strings.ContainsAny(prefix, "\r\n") {
				add(optionAmend, "Yes, and don't ask again for commands that start with `"+prefix+"`", chat.StyleAlways, raw, "p")
			}
		case "network:allow":
			add(optionHost, "Yes, and allow this host in the future", chat.StyleAlways, raw, "p")
		case "network:deny":
			add(optionBlock, "No, and block this host in the future", chat.StyleDeny, raw, "d")
		case "decline":
			add(optionDeny, "No, continue without running it", chat.StyleDeny, raw, "d")
		case "cancel":
			add(optionCancel, "No, and tell Codex what to do differently", chat.StyleDeny, raw, "n")
		}
	}
	return options, wire
}

// granting are the answers to a request for more access, in the terminal's words.
var granting = []chat.Option{
	{ID: optionAllow, Label: "Yes, grant these permissions for this turn", Style: chat.StyleAllow, Key: "y"},
	{ID: optionStrict, Label: "Yes, grant for this turn with strict auto review", Style: chat.StyleAlways, Key: "r"},
	{ID: optionAlways, Label: "Yes, grant these permissions for this session", Style: chat.StyleAlways, Key: "a"},
	{ID: optionDeny, Label: "No, continue without permissions", Style: chat.StyleDeny, Key: "d"},
}

// older are the answers to the requests of Codex's older form, which lists
// no decisions of its own.
var older = []chat.Option{
	{ID: optionAllow, Label: "Yes, proceed", Style: chat.StyleAllow, Key: "y"},
	{ID: optionAlways, Label: "Yes, and don't ask again for this command in this session", Style: chat.StyleAlways, Key: "a"},
	{ID: optionDeny, Label: "No, continue without running it", Style: chat.StyleDeny, Key: "d"},
	{ID: optionCancel, Label: "No, and tell Codex what to do differently", Style: chat.StyleDeny, Key: "n"},
}

// elicitation takes in a form or a link an MCP server asks the person to
// fill in or open, through Codex. A form Relay can lay out is asked as
// questions; a link is shown with the server's message. Anything else is
// turned down at once, so that the server and Codex do not wait on an
// answer that will never come, and the person is told.
func (c *Chat) elicitation(m message, line []byte) {
	var p struct {
		Thread  string     `json:"threadId"`
		Turn    string     `json:"turnId"`
		Server  string     `json:"serverName"`
		Mode    string     `json:"mode"`
		Message string     `json:"message"`
		URL     string     `json:"url"`
		Schema  *chat.Form `json:"requestedSchema"`
	}
	if json.Unmarshal(m.Params, &p) != nil {
		c.refuse(m)
		return
	}
	waiting := request{id: m.ID, method: m.Method, labels: map[string]string{}}
	ask := chat.Ask{Kind: chat.AskQuestion, Title: "Has a question from " + p.Server, Detail: p.Message}
	switch {
	case p.Mode == "url" && secure(p.URL):
		ask.Kind, ask.Title, ask.Detail = chat.AskPermission, "Asks you to open a link for "+p.Server, strings.TrimSpace(p.Message+"\n"+p.URL)
		ask.Options = []chat.Option{
			{ID: "accept", Label: "Accept", Style: chat.StyleAllow, Default: true},
			{ID: "decline", Label: "Decline and continue", Style: chat.StyleDeny},
			{ID: "cancel", Label: "Cancel this request", Style: chat.StyleDeny},
		}
	case p.Mode == "form" && p.Schema != nil:
		ask.Questions = p.Schema.Questions(p.Message)
		waiting.form, waiting.asked = p.Schema, &chat.Ask{Questions: ask.Questions}
	}
	if len(ask.Options) == 0 && len(ask.Questions) == 0 {
		c.refuse(m)
		c.notice("", "The MCP server "+p.Server+" asked for something Relay cannot show yet, so it was turned down.")
		return
	}
	for _, o := range ask.Options {
		waiting.labels[o.ID] = o.Label
	}
	c.put(m, waiting, ask, p.Thread, p.Turn, "mcp_elicitation", "", line)
}

// secure says a link is a web address over HTTPS, the only kind shown.
func secure(link string) bool {
	scheme, rest, found := strings.Cut(link, ":")
	return found && strings.EqualFold(scheme, "https") && strings.HasPrefix(rest, "//") && len(rest) > 2
}
