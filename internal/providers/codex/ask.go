package codex

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
)

// The answers an approval takes. Each stands for one decision Codex offers.
const (
	optionAllow  = "allow"
	optionAlways = "always"
	optionSaved  = "saved"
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

// toolCall is what Codex says, beside the form, of a tool of an MCP server it
// wants to run. It asks for the person's word with a form that has no fields.
type toolCall struct {
	Kind      string                     `json:"codex_approval_kind"`
	Persist   json.RawMessage            `json:"persist"`
	Tool      string                     `json:"tool_name"`
	Connector string                     `json:"connector_name"`
	Params    map[string]json.RawMessage `json:"tool_params"`
	Shown     []struct {
		Name  string          `json:"display_name"`
		Value json.RawMessage `json:"value"`
	} `json:"tool_params_display"`
}

// given lists what the tool would be given, a line each, by the names Codex
// shows for it when it has them.
func (t toolCall) given() string {
	var lines []string
	add := func(name string, value json.RawMessage) {
		text := string(value)
		_ = json.Unmarshal(value, &text)
		lines = append(lines, name+": "+text)
	}
	for _, one := range t.Shown {
		add(one.Name, one.Value)
	}
	if len(lines) == 0 {
		for _, name := range slices.Sorted(maps.Keys(t.Params)) {
			add(name, t.Params[name])
		}
	}
	return strings.Join(lines, "\n")
}

// remembers says whether Codex offers to keep a yes for as long as named. It
// names one length of time, or lists them.
func (t toolCall) remembers(long string) bool {
	var one string
	var all []string
	if json.Unmarshal(t.Persist, &one) != nil {
		_ = json.Unmarshal(t.Persist, &all)
	}
	return one == long || slices.Contains(all, long)
}

// answers are those Codex's terminal gives for the tool, with the reply each
// one stands for.
func (t toolCall) answers() ([]chat.Option, map[string]json.RawMessage) {
	options := []chat.Option{{ID: optionAllow, Label: "Allow", Hint: "Run the tool and continue", Style: chat.StyleAllow, Default: true}}
	wire := map[string]json.RawMessage{
		optionAllow:  json.RawMessage(`{"action":"accept","content":null,"_meta":null}`),
		optionCancel: json.RawMessage(`{"action":"cancel","content":null,"_meta":{"codex_approval_cancellation_reason":"user"}}`),
	}
	if t.remembers("session") {
		options = append(options, chat.Option{ID: optionAlways, Label: "Allow for this session", Hint: "Run the tool and remember this choice for this session", Style: chat.StyleAlways})
		wire[optionAlways] = json.RawMessage(`{"action":"accept","content":null,"_meta":{"persist":"session"}}`)
	}
	if t.remembers("always") {
		options = append(options, chat.Option{ID: optionSaved, Label: "Always allow", Hint: "Run the tool and remember this choice for future tool calls", Style: chat.StyleAlways})
		wire[optionSaved] = json.RawMessage(`{"action":"accept","content":null,"_meta":{"persist":"always"}}`)
	}
	return append(options, chat.Option{ID: optionCancel, Label: "Cancel", Hint: "Cancel this tool call", Style: chat.StyleDeny}), wire
}

// elicitation takes in a form or a link an MCP server asks the person to
// fill in or open, through Codex, and Codex's own request to run a tool of
// such a server. A form Relay can lay out is asked as questions; a link is
// shown with the server's message, and a tool with what it would be given
// and the answers Codex offers. Anything else is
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
		// Meta is anything the server likes, so it is read apart.
		Meta json.RawMessage `json:"_meta"`
	}
	if json.Unmarshal(m.Params, &p) != nil {
		c.refuse(m)
		return
	}
	var tool toolCall
	_ = json.Unmarshal(p.Meta, &tool)
	name := "mcp_elicitation"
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
	case p.Mode == "form" && p.Schema != nil && tool.Kind == "mcp_tool_call" && len(p.Schema.Properties)+len(p.Schema.Required) == 0:
		name = "mcp__" + p.Server + "__" + tool.Tool
		ask.Kind, ask.Title, ask.Detail = chat.AskPermission, "Asks before using "+firstText(tool.Connector, p.Server), p.Server+": "+tool.Tool
		ask.Note, ask.Prompt = tool.given(), p.Message
		ask.Options, waiting.wire = tool.answers()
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
	c.put(m, waiting, ask, p.Thread, p.Turn, name, "", line)
}

// secure says a link is a web address over HTTPS, the only kind shown.
func secure(link string) bool {
	scheme, rest, found := strings.Cut(link, ":")
	return found && strings.EqualFold(scheme, "https") && strings.HasPrefix(rest, "//") && len(rest) > 2
}
