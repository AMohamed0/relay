package codex

// counted takes in how many tokens the thread has used, which Codex tells
// after each request to the model, and adds what is new to the turn it
// names. The first count since the program started is the request's own:
// the thread's count may hold turns from before. The lock is held.
func (c *Chat) counted(turn string, u tokenUsage) {
	add := u.Last
	if c.seen.TotalTokens > 0 && u.Total.TotalTokens >= c.seen.TotalTokens {
		add = tokenCount{
			TotalTokens:  u.Total.TotalTokens - c.seen.TotalTokens,
			InputTokens:  max(0, u.Total.InputTokens-c.seen.InputTokens),
			OutputTokens: max(0, u.Total.OutputTokens-c.seen.OutputTokens),
		}
	}
	c.seen = u.Total
	if turn == "" {
		return
	}
	if c.spent == nil {
		c.spent = map[string]tokenCount{}
	}
	was := c.spent[turn]
	c.spent[turn] = tokenCount{TotalTokens: was.TotalTokens + add.TotalTokens, InputTokens: was.InputTokens + add.InputTokens, OutputTokens: was.OutputTokens + add.OutputTokens}
}

// turnSpent is what a turn that has ended used. Turns run one at a time, so
// what is counted for any other is let go too.
func (c *Chat) turnSpent(turn string) (in, out int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	used := c.spent[turn]
	c.spent = nil
	return used.InputTokens, used.OutputTokens
}
