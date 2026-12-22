package claude

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/AMohamed0/relay/internal/events"
)

// Said reads a conversation Claude Code keeps for a folder and calls each
// with what the person and Claude Code said in it, in order: who is "you"
// or "reply". It stops when each returns false. Tool calls, what tools
// returned and Claude Code's own notes are left out. The file is read where
// Claude Code keeps it, and nothing of it is kept.
func Said(home, dir, conversation string, each func(who, text string) bool) error {
	if home == "" || !filepath.IsAbs(dir) || !events.SafeID(conversation) {
		return errors.New("claude: a conversation is read with the home folder, an absolute folder and its ID")
	}
	file, err := os.Open(filepath.Join(projectFolder(home, dir), conversation+".jsonl"))
	if err != nil {
		return err
	}
	defer file.Close()
	lines := bufio.NewScanner(file)
	lines.Buffer(make([]byte, 64<<10), 64<<20)
	for lines.Scan() {
		var m struct {
			Type      string `json:"type"`
			Meta      bool   `json:"isMeta"`
			Sidechain bool   `json:"isSidechain"`
			Compact   bool   `json:"isCompactSummary"`
			Message   struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(lines.Bytes(), &m) != nil || m.Meta || m.Sidechain || m.Compact || (m.Type != "user" && m.Type != "assistant") {
			continue
		}
		who := "you"
		if m.Type == "assistant" {
			who = "reply"
		}
		var text string
		if json.Unmarshal(m.Message.Content, &text) == nil {
			if text = commandText(text); said(text) && !each(who, text) {
				return nil
			}
			continue
		}
		var blocks []content
		if json.Unmarshal(m.Message.Content, &blocks) != nil {
			continue
		}
		for _, b := range blocks {
			if b.Type == "text" && said(b.Text) && !each(who, b.Text) {
				return nil
			}
		}
	}
	return lines.Err()
}
