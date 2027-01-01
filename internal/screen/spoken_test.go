package screen

import (
	"encoding/json"
	"strings"
	"testing"
)

// The screens are Claude Code 2.1.358's, in the words of its screen reader
// mode. The cursor stands where ‸ is.
func TestSpokenScreensBecomePages(t *testing.T) {
	lines := func(p Page) (told []string) {
		for _, line := range append(append([]Line{}, p.Lead...), p.Text...) {
			var text strings.Builder
			for _, span := range line {
				text.WriteString(span.Text)
			}
			told = append(told, text.String())
		}
		return told
	}
	for name, c := range map[string]struct {
		screen string
		want   Page
		told   []string
	}{
		"numbers": {
			"Theme\nChoose the text style that looks best with your terminal\n1. Auto (match terminal)\n2. current: Dark mode\n3. Light mode\nSelect with numbers [1-3]. Then Enter to submit:‸\nesc to cancel",
			Page{Title: "Theme", Numbers: true, Options: []Choice{{Label: "Auto (match terminal)", Number: 1}, {Label: "Dark mode", Number: 2, Current: true}, {Label: "Light mode", Number: 3}}, Keys: []Key{{"esc", "Cancel"}}},
			[]string{"Choose the text style that looks best with your terminal"},
		},
		"a line that cannot be chosen": {
			"Memory\n1. (disabled) Auto-memory, off. can't be turned on here\n2. User instructions, Saved in ~/notes.md\nSelect with numbers [1-2]. Then Enter to submit:‸\nesc to close",
			Page{Title: "Memory", Numbers: true, Options: []Choice{{Label: "Auto-memory", Note: "Unavailable: can't be turned on here", Number: 1, Check: "off"}, {Label: "User instructions", Note: "Saved in ~/notes.md", Number: 2}}, Keys: []Key{{"esc", "Close"}}},
			nil,
		},
		"groups": {
			"MCP servers\n3 servers\n\nUser MCPs\n1. connected: docs, 26 tools\n2. connecting: search\n\nOther MCPs\n3. failed: files\nSelect with numbers [1-3]. Then Enter to submit:‸\nesc to close",
			Page{Title: "MCP servers", Numbers: true, Options: []Choice{{Label: "docs", Note: "connected · 26 tools", Number: 1, Group: "User MCPs"}, {Label: "search", Note: "connecting", Number: 2, Group: "User MCPs"}, {Label: "files", Note: "failed", Number: 3, Group: "Other MCPs"}}, Keys: []Key{{"esc", "Close"}}},
			[]string{"3 servers"},
		},
		"tabs and switches": {
			"Settings  Status  Config (selected)  Usage   Stats\nConfig tab\n1. Auto-compact, on\n2. Time format, auto\n3. Reduce motion, off\nSelect with numbers [1-3]. Then Enter to submit:‸\n←/→ to switch · esc to close",
			Page{Title: "Settings", Numbers: true, Tabs: []Tab{{Label: "Status"}, {Label: "Config", On: true}, {Label: "Usage"}, {Label: "Stats"}}, Options: []Choice{{Label: "Auto-compact", Number: 1, Check: "on"}, {Label: "Time format", Note: "auto", Number: 2}, {Label: "Reduce motion", Number: 3, Check: "off"}}, Keys: []Key{{"esc", "Close"}}},
			nil,
		},
		"a field": {
			"Add allow permission rule\nPermission rules are a tool name.\nRule\n> Bash(ls)‸\n\nenter to continue · esc to cancel",
			Page{Title: "Add allow permission rule", Input: &Input{Label: "Rule", Value: "Bash(ls)"}, Keys: []Key{{"enter", "Continue"}, {"esc", "Cancel"}}},
			[]string{"Permission rules are a tool name."},
		},
		"a list one moves in": {
			"Skills\n96 skills\nSearch skills…\non: docs, user · ~340 tokens‸\noff: slides, user · ~150 tokens\n4 more below\n↑/↓ to navigate · space to change · / to search · esc to close",
			Page{Title: "Skills", Below: true, Options: []Choice{{Label: "docs", Note: "user · ~340 tokens", Check: "on", At: true}, {Label: "slides", Note: "user · ~150 tokens", Check: "off"}}, Keys: []Key{{"space", "Change"}, {"/", "Search"}, {"esc", "Close"}}},
			[]string{"96 skills"},
		},
		"a question before it starts": {
			"Permission Required: Trust this folder?\n> /srv/notes\nFiles here can run code without asking.\ny. Yes, I trust this folder\nn. No, exit\nEnter y/n:‸\nenter to confirm · esc to cancel",
			Page{Title: "Permission Required: Trust this folder?", Numbers: true, Options: []Choice{{Label: "Yes, I trust this folder", Letter: "y"}, {Label: "No, exit", Letter: "n"}}, Keys: []Key{{"enter", "Confirm"}, {"esc", "Cancel"}}},
			[]string{"> /srv/notes", "Files here can run code without asking."},
		},
	} {
		t.Run(name, func(t *testing.T) {
			before, _, _ := strings.Cut(c.screen, "‸")
			y := strings.Count(before, "\n")
			x := len([]rune(before[strings.LastIndex(before, "\n")+1:]))
			v, _ := shown(t, 200, 20, strings.ReplaceAll(strings.Replace(c.screen, "‸", "", 1), "\n", "\r\n"))
			page := ReadSpoken(v.frame().Rows, x, y)
			told := lines(page)
			page.ID, page.Lead, page.Text = "", nil, nil
			got, _ := json.Marshal(page)
			want, _ := json.Marshal(c.want)
			if string(got) != string(want) {
				t.Errorf("read  %s\nwant %s", got, want)
			}
			if strings.Join(told, "|") != strings.Join(c.told, "|") {
				t.Errorf("told %q, want %q", told, c.told)
			}
		})
	}
}
