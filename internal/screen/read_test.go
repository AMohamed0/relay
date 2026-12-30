package screen

import (
	"encoding/json"
	"strings"
	"testing"
)

// The screens are Antigravity CLI 1.6.5's, below its message box.
func TestDrawnScreensBecomePages(t *testing.T) {
	const bold, dim, grey, off = "\x1b[1m", "\x1b[2m", "\x1b[31m", "\x1b[0m"
	for name, c := range map[string]struct {
		screen string
		want   Page
	}{
		"tabs after a title": {
			grey + "Program" + off + "  " + bold + "general" + off + "  " + dim + "commands" + off + "  " + dim + "shortcuts" + off + "  " + dim + "(←/→ or tab to cycle)" + off + "\n\nIt edits with your permission.\n\nKeyboard: ←/→/tab Switch  esc Close",
			Page{Title: "Program", Tabs: []Tab{{Label: "general", On: true}, {Label: "commands"}, {Label: "shortcuts"}}, Text: []Line{{{Text: "It edits with your permission."}}}, Keys: []Key{{"esc", "Close"}}},
		},
		"a search field with a name": {
			"Settings\n  Search: the\n\n> Color Scheme      dark\n  Seasonal Themes   off\n\nKeyboard: ↑/↓ Navigate  enter Select  esc Clear Search/Exit",
			Page{Title: "Settings", Search: "Search", Query: "the", Options: []Choice{{Label: "Color Scheme", Note: "dark", At: true}, {Label: "Seasonal Themes", Note: "off"}}, Keys: []Key{{"enter", "Select"}, {"esc", "Clear Search/Exit"}}},
		},
		"the one in use": {
			"Projects\n\n> + New project...\n  ● Notes  current\n\n↑/↓ Navigate · enter Select · esc Close",
			Page{Title: "Projects", Options: []Choice{{Label: "+ New project...", At: true}, {Label: "Notes", Note: "current", Current: true}}, Keys: []Key{{"enter", "Select"}, {"esc", "Close"}}},
		},
		"a sign before the title": {
			"  > Import setup\n  It changes nothing yet.\n    [x] Tools\n  › 1. Import selected\n    2. Cancel\n  Use ↑/↓ to move, enter to select, c to customize",
			Page{Title: "Import setup", Lead: []Line{{{Text: "  It changes nothing yet."}}, {{Text: "    [x] Tools"}}}, Options: []Choice{{Label: "Import selected", Number: 1, At: true}, {Label: "Cancel", Number: 2}}, Keys: []Key{{"enter", "Select"}, {"c", "Customize"}}},
		},
		"lines that begin alike, and a legend": {
			"  Keymap\n\n  " + bold + " All " + off + "  " + dim + " Common " + off + "  " + dim + " Unbound (7) " + off + "     " + dim + "›" + off + "\n\n› Global    Copy     ctrl-o\n  Global    Clear    ctrl-l\n  Editor    Undo     ctrl-z\n  Editor    Copy     ctrl-c\n↓\n  left/right group · enter edit shortcut · * custom · - unbound · esc close",
			Page{Title: "Keymap", Below: true, Tabs: []Tab{{Label: "All", On: true}, {Label: "Common"}, {Label: "Unbound (7)"}}, Options: []Choice{{Label: "Global · Copy", Note: "ctrl-o", At: true}, {Label: "Global · Clear", Note: "ctrl-l"}, {Label: "Editor · Undo", Note: "ctrl-z"}, {Label: "Editor · Copy", Note: "ctrl-c"}}, Keys: []Key{{"enter", "Edit shortcut"}, {"esc", "Close"}}},
		},
		"switches, and one that is none": {
			"  Plugins\n\n  " + bold + "All" + off + "   " + dim + "Installed" + off + "\n\n› [*] Mail    Read it\n  [-] Notes   Not here\n\n  ←/→ tabs · enter details · tab toggle · esc close",
			Page{Title: "Plugins", Tabs: []Tab{{Label: "All", On: true}, {Label: "Installed"}}, Options: []Choice{{Label: "Mail", Note: "Read it", Check: "on", At: true}, {Label: "Notes", Note: "Not here"}}, Keys: []Key{{"enter", "Details"}, {"tab", "Toggle"}, {"esc", "Close"}}},
		},
		"a preview beside a list": {
			"Color Scheme\n\n  light                   ╭──────────╮\n> dark                    │ a sample │\n  adaptive                ╰──────────╯\n\nenter Save  esc Cancel",
			Page{Title: "Color Scheme", Plain: true, Keys: []Key{{"up", "Up"}, {"down", "Down"}, {"enter", "Save"}, {"esc", "Cancel"}}, Text: []Line{
				{{Text: "  light                   ╭──────────╮"}}, {{Text: "> dark                      a sample", At: true}}, {{Text: "  adaptive                ╰──────────╯"}},
			}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			v, _ := shown(t, 100, 20, strings.ReplaceAll(c.screen, "\n", "\r\n"))
			page := Read(v.frame().Rows, 0, 0, false)
			page.ID = ""
			got, _ := json.Marshal(page)
			want, _ := json.Marshal(c.want)
			if string(got) != string(want) {
				t.Errorf("read  %s\nwant %s", got, want)
			}
		})
	}
}

// The screens are Codex 0.180.0's. In each of them its message box, or a mark
// like the one it has, stays in sight.
func TestPagesAroundTheMessageBoxAreSeen(t *testing.T) {
	const dim, off, hide = "\x1b[2m", "\x1b[0m", "\x1b[?25l"
	box := "\n\n› " + dim + "Ask anything" + off + "\n\n  model · /folder"
	for name, c := range map[string]struct {
		screen string
		want   *Page
	}{
		"at work on the command": {"  Program" + box + hide, nil},
		"a dialog over it": {
			"  Program\n\n                    Remember things?\n\n                  › 1. Yes, enable  From now on\n                    2. Not now      Keep it off\n\n                    enter select · esc back" + box + hide,
			&Page{Title: "Remember things?", Options: []Choice{{Label: "Yes, enable", Note: "From now on", Number: 1, At: true}, {Label: "Not now", Note: "Keep it off", Number: 2}}, Keys: []Key{{"enter", "Select"}, {"esc", "Back"}}},
		},
		"a field in its place": {
			"  Program\n\n  Name thread\n\n› \x1b7" + dim + "Type a name and press Enter" + off + "\n\n  enter submit · esc back\x1b8",
			&Page{Title: "Name thread", Input: &Input{Label: "Type a name and press Enter"}, Keys: []Key{{"enter", "Submit"}, {"esc", "Back"}}},
		},
		"a drawer beside it": {
			"  Program\n\n                              ─ Presets ─────────────\n\n                                Nothing saved.\n› \x1b7" + dim + "Ask anything" + off + "\n                                n · new   d · delete\n  model · /folder               esc · close\x1b8",
			&Page{Title: "Presets", Text: []Line{{{Text: "  Nothing saved."}}}, Keys: []Key{{"n", "New"}, {"d", "Delete"}, {"esc", "Close"}}},
		},
		"a list with lines between its parts": {
			"  Program\n\n  Status Line\n\n› Choose one\n  Make one\n  ──────────\n  [x] Colors    From the theme\n  ──────────\n  [ ] model     Its name\n\n  enter select · esc back" + hide,
			&Page{Title: "Status Line", Options: []Choice{{Label: "Choose one", At: true}, {Label: "Make one"}, {Label: "Colors", Note: "From the theme", Check: "on"}, {Label: "model", Note: "Its name", Check: "off"}}, Keys: []Key{{"enter", "Select"}, {"esc", "Back"}}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			v, _ := shown(t, 100, 20, strings.ReplaceAll(c.screen, "\n", "\r\n"))
			d := &Desk{manner: Manner{Marks: "›"}, before: []string{"  Program"}, command: "/one"}
			f := v.frame()
			if _, home := d.box(f); home {
				t.Fatal("taken for the message box")
			}
			if d.busy(f) != (c.want == nil) {
				t.Fatalf("at work = %v", c.want != nil)
			}
			if c.want == nil {
				return
			}
			page := d.read(f)
			page.ID = ""
			got, _ := json.Marshal(page)
			want, _ := json.Marshal(c.want)
			if string(got) != string(want) {
				t.Errorf("read  %s\nwant %s", got, want)
			}
		})
	}
}
