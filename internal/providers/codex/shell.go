package codex

import (
	"encoding/json"
	"errors"
	"strings"
)

// Shell runs a command the person typed after "!", through Codex's own
// request for it, as its terminal does. Codex runs the command with the
// thread's shell and shows it as a command of the conversation. It runs
// outside the thread's sandbox, as the person's own command.
func (c *Chat) Shell(command string) error {
	c.mu.Lock()
	thread, ready := c.thread, c.ready && c.stdin != nil
	c.mu.Unlock()
	switch {
	case !ready:
		return errors.New("wait for Codex to finish opening this thread")
	case strings.TrimSpace(command) == "":
		return errors.New("write a command after the exclamation mark")
	}
	return c.call("thread/shellCommand", map[string]string{"threadId": thread, "command": command}, func(_ json.RawMessage, no *refusal) {
		if no != nil {
			c.notice("", "Codex did not run the command: "+no.Message)
		}
	})
}
