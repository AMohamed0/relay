package antigravity

import "github.com/AMohamed0/relay/internal/chat"

// Shell runs a command the person typed after "!", as agy's terminal does in
// its shell mode: in the session's folder, with what it printed shown in the
// conversation. agy has no request for this, so Relay runs the command. The
// output is shown and is not sent to agy.
func (c *Chat) Shell(command string) error {
	c.mu.Lock()
	ctx, gone := c.running, c.stdin == nil
	c.mu.Unlock()
	if gone || ctx == nil {
		return errGone
	}
	go chat.ShellStep(ctx, c.to, c.Dir, c.Env, command)
	return nil
}
