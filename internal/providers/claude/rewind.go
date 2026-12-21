package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// rewindRequest starts the ID of each request to go back to an earlier
// message. What is taken back and the message follow it.
const rewindRequest = "relay-rewind-"

// checkpoints is the setting that has Claude Code keep the files as they
// were at each message when it runs without its screen. Its rewind of files
// answers "File rewinding is not enabled." without it.
const checkpoints = "CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING=true"

// rewinds are the ways Claude Code's terminal offers to go back, in its order.
var rewinds = []string{
	chat.RewindBoth,
	chat.RewindConversation,
	chat.RewindCode,
	chat.RewindSummarizeFrom,
	chat.RewindSummarizeUpTo,
}

// Rewind goes back to before a message of the person's, the way Claude
// Code's /rewind does: the files it changed since, the conversation, both, or
// summarizing from/up to that point. Claude Code is asked for each, and what
// it answers is what happens.
func (c *Chat) Rewind(item, what string) error {
	message, isUser := strings.CutPrefix(item, "user:")
	switch {
	case !isUser || !events.SafeID(message):
		return errors.New("pick one of your own messages to go back to")
	case what == chat.RewindSummarizeFrom || what == chat.RewindSummarizeUpTo:
		c.mu.Lock()
		prompt := c.userText[item]
		c.mu.Unlock()
		direction := "starting from"
		if what == chat.RewindSummarizeUpTo {
			direction = "up to"
		}
		instruction := "Summarize the conversation " + direction + " the selected prompt."
		if snippet := strings.TrimSpace(strings.SplitN(prompt, "\n", 2)[0]); snippet != "" {
			if runes := []rune(snippet); len(runes) > 120 {
				snippet = string(runes[:120]) + "…"
			}
			instruction = fmt.Sprintf("Summarize the conversation %s the user prompt %q.", direction, snippet)
		}
		return c.say("/compact "+instruction, false)
	case what != chat.RewindBoth && what != chat.RewindConversation && what != chat.RewindCode:
		return errors.New("that is not a way Claude Code goes back")
	}
	// The conversation is asked for first. Claude Code answers in turn, so
	// what it says of the files comes after the conversation is cut, and
	// stays in it.
	if what != chat.RewindCode {
		if err := c.write(map[string]any{"type": "control_request", "request_id": rewindRequest + "talk:" + item,
			"request": map[string]string{"subtype": "rewind_conversation", "target_message_uuid": message}}); err != nil {
			return err
		}
	}
	if what == chat.RewindConversation {
		return nil
	}
	return c.write(map[string]any{"type": "control_request", "request_id": rewindRequest + "code:" + item,
		"request": map[string]string{"subtype": "rewind_files", "user_message_id": message}})
}

// rewound reads what Claude Code answered to going back. The conversation
// is cut only when Claude Code says it went back, and a refusal is told in
// its own words.
func (c *Chat) rewound(id string, ok bool, raw json.RawMessage, problem string) {
	kind, item, _ := strings.Cut(strings.TrimPrefix(id, rewindRequest), ":")
	var answer struct {
		Rewound    bool     `json:"rewound"`
		Can        bool     `json:"canRewind"`
		Error      string   `json:"error"`
		Reason     string   `json:"reason"`
		Changed    []string `json:"filesChanged"`
		Insertions int      `json:"insertions"`
		Deletions  int      `json:"deletions"`
	}
	_ = json.Unmarshal(raw, &answer)
	why := strings.TrimSpace(problem + " " + answer.Error + " " + answer.Reason)
	notice := func(text string, warn bool) {
		c.to.Put(chat.Item{ID: "notice:" + id, Kind: chat.KindNotice, Text: text, Warn: warn, Done: true})
	}
	switch {
	case kind == "talk" && ok && answer.Rewound:
		chat.Cut(c.to, item)
		c.mu.Lock()
		c.resting = true
		c.mu.Unlock()
		c.to.State(chat.State{Status: chat.StatusIdle})
	case kind == "talk":
		notice(strings.TrimSpace("Claude Code did not restore the conversation. "+why), true)
	case ok && answer.Can:
		notice(fmt.Sprintf("Restored %d files (+%d -%d).", len(answer.Changed), answer.Insertions, answer.Deletions), false)
	default:
		notice(strings.TrimSpace("Claude Code did not restore the code. "+why), true)
	}
}
