package antigravity

import "github.com/AMohamed0/relay/internal/chat"

// Shell runs a command the person typed after "!", as agy's terminal does in
// its shell mode: in the session's folder, with what it printed shown in the
// conversation. agy has no request for this, so Relay runs the command. The
// output is shown and is not sent to agy.
func (c *Chat) Shell(command string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stdin == nil || c.running == nil {
		return errGone
	}
	ctx, done := c.shells.Begin(c.running)
	dir := c.Dir
	// With no turn open the command is what the session works on, and what
	// a stop ends.
	c.atRest(chat.State{Status: chat.StatusWorking})
	go func() {
		chat.ShellStep(ctx, c.to, dir, c.Env, command)
		c.mu.Lock()
		defer c.mu.Unlock()
		done()
		if c.stdin != nil && !c.shells.Running() {
			c.atRest(chat.State{Status: chat.StatusDone})
		}
	}()
	return nil
}

// atRest says what the session is doing, unless agy itself is doing
// something or waits for an answer. The caller holds the lock.
func (c *Chat) atRest(s chat.State) {
	if c.ready && c.turn == nil && len(c.asks) == 0 {
		c.to.State(s)
	}
}
