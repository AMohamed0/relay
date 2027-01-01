package antigravity

import "github.com/AMohamed0/relay/internal/chat"

// Shell runs a command the person typed after "!", as agy's terminal does in
// its shell mode: in the session's folder, with what it printed shown in the
// conversation. agy has no request for this, so Relay runs the command. The
// output is shown and is not sent to agy.
func (c *Chat) Shell(command string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.away() {
		return errAway
	}
	if c.stdin == nil || c.running == nil {
		return errGone
	}
	ctx, done := c.shells.Begin(c.running)
	dir, to := c.Dir, c.to
	if c.recall != nil {
		to = c.recall.Sink
	}
	if c.ready {
		c.resume()
	}
	go func() {
		chat.ShellStep(ctx, to, dir, c.Env, command)
		c.mu.Lock()
		defer c.mu.Unlock()
		done()
		if c.stdin != nil && c.ready {
			c.resume()
		}
	}()
	return nil
}
