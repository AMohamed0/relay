package antigravity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
)

// remembered is an answer Relay adds to an agy prompt, which agy's own
// terminal offers and its protocol does not: a rule saved to agy's settings
// before agy is answered, or a change to Auto mode after it.
type remembered struct {
	// list is allow or deny, and rule the rule in agy's own form, such as
	// command(npm test).
	list, rule string
	// answer is agy's own answer the person's pick comes to.
	answer string
	// auto changes agy to Auto mode once it is answered.
	auto bool
}

// settingsPath is agy's settings file, where its terminal saves the rules
// the person agrees to.
func settingsPath(home string) string {
	return filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
}

// rememberings works out the answers agy's terminal adds to a prompt about
// a step, in its words: always allow or always deny a command, or a file
// read, from now on; and, for a command, go on in Auto mode. allow and deny
// are agy's own answers each comes to.
func (c *Chat) rememberings(tool chat.Tool, path, allow, deny string) (yes, no []chat.Option, kept map[string]remembered) {
	kept = map[string]remembered{}
	if c.Home == "" {
		return nil, nil, kept
	}
	add := func(into *[]chat.Option, id, label, style string, r remembered) {
		*into = append(*into, chat.Option{ID: id, Label: label, Style: style})
		kept[id] = r
	}
	switch {
	case tool.Verb == "Ran" && tool.Title != "" && !strings.ContainsAny(tool.Title, "\n\r()") && allow != "" && deny != "":
		command := tool.Title
		add(&yes, "relay:allow", "Yes, and always allow for commands that start with '"+command+"' (Persist to settings.json)", chat.StyleAlways,
			remembered{list: "allow", rule: "command(" + command + ")", answer: allow})
		if c.menu.mode != "auto" && slices.ContainsFunc(c.menu.modes, func(m chat.Mode) bool { return m.ID == "auto" }) {
			add(&yes, "relay:auto", "Yes, and use Auto mode until you exit", chat.StyleAlways, remembered{answer: allow, auto: true})
		}
		add(&no, "relay:deny", "No, and always deny for commands that start with '"+command+"' (Persist to settings.json)", chat.StyleDeny,
			remembered{list: "deny", rule: "command(" + command + ")", answer: deny})
	case tool.Verb == "Read" && filepath.IsAbs(path) && !strings.ContainsAny(path, "\n\r()") && allow != "" && deny != "":
		add(&yes, "relay:allow", "Yes, and always allow access to '"+path+"' (Persist to settings.json)", chat.StyleAlways,
			remembered{list: "allow", rule: "read_file(" + path + ")", answer: allow})
		add(&no, "relay:deny", "No, and always deny access to '"+path+"' (Persist to settings.json)", chat.StyleDeny,
			remembered{list: "deny", rule: "read_file(" + path + ")", answer: deny})
	}
	return yes, no, kept
}

// persist adds a rule to the allow or deny list of agy's settings, as its
// terminal does for an always answer. A rule already there is not added
// twice. Every other setting is kept, and the file is replaced in one step,
// readable only by the person, as agy itself writes it.
func persist(path, list, rule string) error {
	if list != "allow" && list != "deny" {
		return errors.New("antigravity: a rule goes in the allow or the deny list")
	}
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("antigravity: %w", err)
	}
	file := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &file); err != nil {
			return fmt.Errorf("antigravity: agy's settings are not JSON Relay can read: %w", err)
		}
	}
	permissions := map[string]json.RawMessage{}
	if have := file["permissions"]; len(have) > 0 {
		if err := json.Unmarshal(have, &permissions); err != nil {
			return fmt.Errorf("antigravity: agy's permissions are not JSON Relay can read: %w", err)
		}
	}
	var rules []string
	if have := permissions[list]; len(have) > 0 {
		if err := json.Unmarshal(have, &rules); err != nil {
			return fmt.Errorf("antigravity: agy's %s rules are not a list Relay can read: %w", list, err)
		}
	}
	if slices.Contains(rules, rule) {
		return nil
	}
	permissions[list], _ = json.Marshal(append(rules, rule))
	file["permissions"], _ = json.Marshal(permissions)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("antigravity: %w", err)
	}
	return writeHooks(path, file)
}
