package codex

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/AMohamed0/relay/internal/events"
)

// Said reads a thread Codex keeps and calls each with what the person and
// Codex said in it, in order: who is "you" or "reply". It stops when each
// returns false. Codex keeps each thread as a file of lines under its home,
// in a folder for the day it began, named after the thread. Only messages
// are read: the instructions Codex is given, its reasoning and its tool
// calls are left out. Nothing of the file is kept. codexHome is Codex's
// own folder, CODEX_HOME, and empty means ~/.codex.
func Said(home, codexHome, thread string, each func(who, text string) bool) error {
	if !events.SafeID(thread) {
		return errors.New("codex: a thread is read by its ID")
	}
	if codexHome == "" {
		if home == "" {
			return errors.New("codex: a thread is read from the home folder")
		}
		codexHome = filepath.Join(home, ".codex")
	}
	found, err := filepath.Glob(filepath.Join(codexHome, "sessions", "*", "*", "*", "rollout-*-"+thread+".jsonl"))
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return os.ErrNotExist
	}
	file, err := os.Open(found[0])
	if err != nil {
		return err
	}
	defer file.Close()
	lines := bufio.NewScanner(file)
	lines.Buffer(make([]byte, 64<<10), 64<<20)
	for lines.Scan() {
		var line struct {
			Type    string `json:"type"`
			Payload struct {
				Type    string `json:"type"`
				Message string `json:"message"`
				Item    struct {
					Type    string `json:"type"`
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"item"`
			} `json:"payload"`
		}
		if json.Unmarshal(lines.Bytes(), &line) != nil || line.Type != "event_msg" {
			continue
		}
		p := line.Payload
		var who string
		var texts []string
		switch {
		case p.Type == "item_completed" && strings.EqualFold(p.Item.Type, "userMessage"):
			who = "you"
		case p.Type == "item_completed" && strings.EqualFold(p.Item.Type, "agentMessage"):
			who = "reply"
		case p.Type == "user_message":
			who, texts = "you", []string{p.Message}
		case p.Type == "agent_message":
			who, texts = "reply", []string{p.Message}
		default:
			continue
		}
		for _, c := range p.Item.Content {
			texts = append(texts, c.Text)
		}
		for _, text := range texts {
			if strings.TrimSpace(text) != "" && !each(who, text) {
				return nil
			}
		}
	}
	return lines.Err()
}
