// Package prompts shares the person's prompt history with each provider's
// own terminal. Each provider keeps what was typed into it in one file of
// JSON lines. Relay reads that file, so that Up in a session recalls what
// was typed in the provider's terminal, and adds to it what the person
// sends from Relay, so that the terminal recalls that too.
package prompts

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Book is where the providers keep their histories.
type Book struct {
	// Home is the person's home folder.
	Home string
	// CodexHome is the folder Codex keeps its files in when the person has
	// moved it. Empty means .codex in the home folder.
	CodexHome string
}

// tail is how much of the end of a history file is read. The files only
// grow, and the newest prompts are the ones recalled.
const tail = 2 << 20

// longest is the longest prompt kept. A longer one is not worth recalling
// with the Up key, and the providers' terminals keep whole pastes out too.
const longest = 64 << 10

// line is one prompt as each provider writes it. Claude Code and
// Antigravity call the text display, and Codex calls it text.
type line struct {
	Display   string `json:"display"`
	Text      string `json:"text"`
	Project   string `json:"project"`
	Workspace string `json:"workspace"`
}

func (b Book) path(provider string) string {
	switch provider {
	case "claude":
		return filepath.Join(b.Home, ".claude", "history.jsonl")
	case "codex":
		if b.CodexHome != "" {
			return filepath.Join(b.CodexHome, "history.jsonl")
		}
		return filepath.Join(b.Home, ".codex", "history.jsonl")
	case "antigravity":
		return filepath.Join(b.Home, ".gemini", "antigravity-cli", "history.jsonl")
	}
	return ""
}

// Read returns what the person typed into a provider, newest first, at most
// limit prompts. Claude Code and Antigravity recall by folder, so only the
// prompts typed in dir are theirs. Codex recalls everything. A prompt typed
// twice in a row is returned once. A provider with no history has none.
func (b Book) Read(provider, dir string, limit int) ([]string, error) {
	path := b.path(provider)
	if path == "" || b.Home == "" {
		return nil, errors.New("prompts: no history is kept for " + provider)
	}
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	whole := true
	if info, err := file.Stat(); err == nil && info.Size() > tail {
		whole = false
		if _, err := file.Seek(-tail, io.SeekEnd); err != nil {
			return nil, err
		}
	}
	data, err := io.ReadAll(io.LimitReader(file, tail))
	if err != nil {
		return nil, err
	}
	rows := bytes.Split(data, []byte("\n"))
	if !whole && len(rows) > 0 {
		// The read began in the middle of a line.
		rows = rows[1:]
	}
	var out []string
	for i := len(rows) - 1; i >= 0 && len(out) < limit; i-- {
		var l line
		if len(rows[i]) == 0 || json.Unmarshal(rows[i], &l) != nil {
			continue
		}
		text := l.Display
		if provider == "codex" {
			text = l.Text
		}
		switch {
		case strings.TrimSpace(text) == "", len(text) > longest:
			continue
		case provider == "claude" && l.Project != dir, provider == "antigravity" && l.Workspace != dir:
			continue
		case len(out) > 0 && out[len(out)-1] == text:
			continue
		}
		out = append(out, text)
	}
	return out, nil
}

// Add writes a prompt the person sent from Relay to the provider's history,
// in the provider's own form, so that its terminal recalls it. Nothing is
// written for a provider that keeps no files on this Mac, or for Codex when
// the person has told it to keep no history.
func (b Book) Add(provider, dir, conversation, text string, at time.Time) error {
	path := b.path(provider)
	if path == "" || b.Home == "" || strings.TrimSpace(text) == "" || len(text) > longest {
		return nil
	}
	if folder, err := os.Stat(filepath.Dir(path)); errors.Is(err, fs.ErrNotExist) || (err == nil && !folder.IsDir()) {
		return nil
	} else if err != nil {
		return err
	}
	var entry any
	switch provider {
	case "claude":
		entry = struct {
			Display string         `json:"display"`
			Pasted  map[string]any `json:"pastedContents"`
			At      int64          `json:"timestamp"`
			Project string         `json:"project"`
			Session string         `json:"sessionId"`
		}{text, map[string]any{}, at.UnixMilli(), dir, conversation}
	case "codex":
		if b.silent(filepath.Join(filepath.Dir(path), "config.toml")) {
			return nil
		}
		entry = struct {
			Session string `json:"session_id"`
			At      int64  `json:"ts"`
			Text    string `json:"text"`
		}{conversation, at.Unix(), text}
	case "antigravity":
		entry = struct {
			Display      string `json:"display"`
			At           int64  `json:"timestamp"`
			Workspace    string `json:"workspace"`
			Conversation string `json:"conversationId"`
		}{text, at.UnixMilli(), dir, conversation}
	}
	row, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	// One write of one whole line, added at the end: a terminal writing to
	// the same file at the same moment keeps its own line whole too.
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(append(row, '\n'))
	return errors.Join(err, file.Close())
}

// silent reports whether Codex's own settings say to keep no history:
// persistence = "none" under [history].
func (b Book) silent(config string) bool {
	file, err := os.Open(config)
	if err != nil {
		return false
	}
	defer file.Close()
	section := ""
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		text := strings.TrimSpace(lines.Text())
		if strings.HasPrefix(text, "[") {
			section = text
			continue
		}
		key, value, found := strings.Cut(text, "=")
		value, _, _ = strings.Cut(value, "#")
		if found && section == "[history]" && strings.TrimSpace(key) == "persistence" && strings.Trim(strings.TrimSpace(value), `"'`) == "none" {
			return true
		}
	}
	return false
}
