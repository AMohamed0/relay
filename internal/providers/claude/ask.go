package claude

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
)

// offered is one thing Claude Code offers to remember with a yes, as it
// sent it: rules to add, a mode to change to, or folders to add.
type offered struct {
	Type     string   `json:"type"`
	Behavior string   `json:"behavior"`
	Mode     string   `json:"mode"`
	Where    string   `json:"destination"`
	Rules    []rule   `json:"rules"`
	Folders  []string `json:"directories"`
}

type rule struct {
	Tool    string `json:"toolName"`
	Content string `json:"ruleContent"`
}

// saved says where Claude Code keeps what the person agrees to remember, in
// the words of its own files.
var saved = map[string]string{
	"session":         "Until this session ends",
	"localSettings":   "Saved for this project in .claude/settings.local.json",
	"projectSettings": "Saved for this project in .claude/settings.json",
	"userSettings":    "Saved for every project in ~/.claude/settings.json",
}

// label words an offer the way Claude Code's terminal words its second
// answer. An offer Relay cannot word is not shown: the person would not
// know what they agree to.
func (o offered) label() string {
	switch {
	case o.Type == "addRules" && o.Behavior == "allow" && len(o.Rules) > 0:
		// The terminal names a command after a colon, and a site or a tool
		// of an MCP server without one.
		var named []string
		lead := "Yes, and don't ask again for "
		for _, r := range o.Rules {
			switch server, tool, mcp := strings.Cut(strings.TrimPrefix(r.Tool, "mcp__"), "__"); {
			case strings.HasPrefix(r.Tool, "mcp__") && mcp:
				named = append(named, "`"+server+" - "+tool+"`")
			case strings.HasPrefix(r.Content, "domain:"):
				named = append(named, "`"+strings.TrimPrefix(r.Content, "domain:")+"`")
			case r.Content != "":
				lead = "Yes, and don't ask again for: "
				named = append(named, "`"+r.Content+"`")
			default:
				named = append(named, "`"+r.Tool+"`")
			}
		}
		return lead + strings.Join(named, ", ")
	case o.Type == "setMode" && o.Mode == "acceptEdits":
		return "Yes, allow all edits during this session"
	case o.Type == "setMode" && o.Mode == "auto":
		return "Yes, and switch to auto mode"
	case o.Type == "addDirectories" && len(o.Folders) > 0:
		return "Yes, and always allow access to " + strings.Join(o.Folders, ", ") + " from this project"
	}
	return ""
}

// planned words the yes that leaves plan mode for another mode, as the
// terminal's plan prompt does.
var planned = map[string]string{
	"auto":        "Yes, and use auto mode",
	"acceptEdits": "Yes, auto-accept edits",
	skipping:      "Yes, and switch to BYPASS PERMISSIONS (no further prompts) for this session",
}

// The answers a prompt takes. A yes that also remembers something carries
// the number of the offer it stands for.
const (
	optionAllow  = "allow"
	optionAlways = "always"
	optionManual = "manual"
	optionDeny   = "deny"
)

// answers builds the answers to a permission prompt in the terminal's own
// order and words: Yes, a yes for each thing Claude Code offers to remember,
// and No. It returns them with the offers the remembering answers stand
// for, as Claude Code sent them: what is saved, and where, is Claude Code's
// to say, and the person sees where before they pick.
func answers(suggestions []json.RawMessage) ([]chat.Option, []json.RawMessage) {
	options := []chat.Option{{ID: optionAllow, Label: "Yes", Style: chat.StyleAllow}}
	var kept []json.RawMessage
	for _, raw := range suggestions {
		var o offered
		if json.Unmarshal(raw, &o) != nil || o.label() == "" {
			continue
		}
		options = append(options, chat.Option{ID: optionAlways + ":" + strconv.Itoa(len(kept)), Label: o.label(), Hint: saved[o.Where], Style: chat.StyleAlways})
		kept = append(kept, raw)
	}
	return append(options, chat.Option{ID: optionDeny, Label: "No", Style: chat.StyleDeny}), kept
}

// planAnswers builds the answers to a plan: a yes for each mode Claude Code
// offers to go on in, a yes that keeps asking before each edit, and a no
// that takes what should change. With no offer from Claude Code, going on
// with edits accepted is the one the terminal shows.
func planAnswers(suggestions []json.RawMessage) ([]chat.Option, []json.RawMessage) {
	var options []chat.Option
	var kept []json.RawMessage
	for _, raw := range suggestions {
		var o offered
		if json.Unmarshal(raw, &o) != nil || o.Type != "setMode" || planned[o.Mode] == "" {
			continue
		}
		options = append(options, chat.Option{ID: optionAlways + ":" + strconv.Itoa(len(kept)), Label: planned[o.Mode], Style: chat.StyleAllow})
		kept = append(kept, raw)
	}
	if len(kept) == 0 {
		raw, _ := json.Marshal(offered{Type: "setMode", Mode: "acceptEdits", Where: "session"})
		options, kept = append(options, chat.Option{ID: optionAlways + ":0", Label: planned["acceptEdits"], Style: chat.StyleAllow}), append(kept, raw)
	}
	return append(options,
		chat.Option{ID: optionManual, Label: "Yes, manually approve edits", Style: chat.StyleAlways},
		chat.Option{ID: optionDeny, Label: "No, keep planning", Style: chat.StyleDeny},
	), kept
}

// remembered returns the offer an answer stands for, if it stands for one.
func (r request) remembered(option string) (json.RawMessage, bool) {
	number, found := strings.CutPrefix(option, optionAlways+":")
	at, err := strconv.Atoi(number)
	if !found || err != nil || at < 0 || at >= len(r.rules) {
		return nil, false
	}
	return r.rules[at], true
}
