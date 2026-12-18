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
	ctx, dir, gone := c.running, c.Dir, c.stdin == nil
	c.mu.Unlock()
	if gone || ctx == nil {
		return errors.New("Claude Code is not running")
	}
	go func() {
		output := chat.ShellStep(ctx, c.to, dir, c.Env, command)
		// The terminal files a command and its output under these tags.
		_ = c.say("<bash-input>"+html.EscapeString(command)+"</bash-input>\n<bash-stdout>"+html.EscapeString(output)+"</bash-stdout><bash-stderr></bash-stderr>", false)
	}()
	return nil
}
