package claude

import (
	"errors"
	"html"

	"github.com/AMohamed0/relay/internal/chat"
)

// Shell runs a command the person typed after "!", as Claude Code's terminal
// does in its shell mode: in the session's folder, shown in the conversation,
// with its output added to what Claude Code knows, so that it can answer.
// Without its screen Claude Code has no shell mode of its own, so Relay runs
// the command and hands over the output in the form the terminal uses.
func (c *Chat) Shell(command string) error {
	c.mu.Lock()
	if c.stdin == nil || c.running == nil {
		c.mu.Unlock()
		return errors.New("Claude Code is not running")
	}
	ctx, done := c.shells.Begin(c.running)
	dir := c.Dir
	c.mu.Unlock()
	c.resume()
	go func() {
		output := chat.ShellStep(ctx, c.to, dir, c.Env, command)
		// The terminal files a command and its output under these tags.
		text := "<bash-input>" + html.EscapeString(command) + "</bash-input>\n<bash-stdout>" + html.EscapeString(output) + "</bash-stdout><bash-stderr></bash-stderr>"
		var err error
		if ctx.Err() != nil {
			// The person stopped it, so Claude Code is told and begins no turn.
			err = c.write(map[string]any{
				"type": "user", "parent_tool_use_id": nil, "shouldQuery": false,
				"message": map[string]any{"role": "user", "content": text},
			})
		} else {
			err = c.say(text, false)
		}
		done()
		if err == nil {
			c.resume()
		}
	}()
	return nil
}
