package claude

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// Earlier lists the conversations Claude Code keeps for a folder, newest
// first, at most limit of them: the ones its own /resume lists. Claude Code
// keeps each as a file of lines under a folder named after the working
// folder. A conversation is named by the title Claude Code or the person
// gave it, or else by how it began. Nothing is listed for a folder Claude
// Code never ran in.
func Earlier(home, dir string, limit int) ([]chat.Earlier, error) {
	if home == "" || !filepath.IsAbs(dir) {
		return nil, errors.New("claude: earlier conversations need the home folder and an absolute folder")
	}
	folder := projectFolder(home, dir)
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []chat.Earlier
	for _, entry := range entries {
		id, isLines := strings.CutSuffix(entry.Name(), ".jsonl")
		info, err := entry.Info()
		if !isLines || err != nil || !info.Mode().IsRegular() || !events.SafeID(id) {
			continue
		}
		out = append(out, chat.Earlier{ID: id, UpdatedMs: info.ModTime().UnixMilli()})
	}
	slices.SortFunc(out, func(a, b chat.Earlier) int { return int(b.UpdatedMs/1000 - a.UpdatedMs/1000) })
	listed := out[:0]
	for _, one := range out {
		if len(listed) >= limit {
			break
		}
		// A file with nothing the person said is no conversation to return to.
		if one.Title = titled(filepath.Join(folder, one.ID+".jsonl")); one.Title != "" {
			listed = append(listed, one)
		}
	}
	return listed, nil
}

// projectFolder is where Claude Code keeps the conversations it had in a
// folder: one named after the path, with every character that is not a
// letter or a digit written as a dash.
func projectFolder(home, dir string) string {
	named := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, dir)
	return filepath.Join(home, ".claude", "projects", named)
}

// titled reads the start of a conversation's file for its name: the title
// it was given, or the first thing the person said in it.
func titled(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	lines := bufio.NewReader(file)
	first := ""
	for read := 0; read < 4<<20; {
		line, err := lines.ReadBytes('\n')
		read += len(line)
		var m struct {
			Type      string `json:"type"`
			Title     string `json:"customTitle"`
			AITitle   string `json:"aiTitle"`
			Summary   string `json:"summary"`
			Sidechain bool   `json:"isSidechain"`
			Meta      bool   `json:"isMeta"`
			Compact   bool   `json:"isCompactSummary"`
			Message   struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &m) == nil {
			if given := strings.TrimSpace(m.Title + m.AITitle + m.Summary); given != "" && (m.Type == "custom-title" || m.Type == "ai-title" || m.Type == "summary") {
				return chat.Brief(given)
			}
			if first == "" && m.Type == "user" && !m.Sidechain && !m.Meta && !m.Compact {
				var text string
				if json.Unmarshal(m.Message.Content, &text) == nil && said(text) {
					first = chat.Brief(text)
				}
			}
		}
		if err != nil {
			break
		}
	}
	return first
}
