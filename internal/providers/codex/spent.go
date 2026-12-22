package codex

// counted takes in how many tokens the thread has used, which Codex tells
// after each request to the model, and adds what is new to the turn it
// names. The first count since the program started is the request's own:
// the thread's count may hold turns from before. The lock is held.
func (c *Chat) counted(turn string, u tokenUsage) {
	add := u.Last
	if c.seen.TotalTokens > 0 && u.Total.TotalTokens >= c.seen.TotalTokens {
		add = tokenCount{
			CachedInputTokens: max(0, u.Total.CachedInputTokens-c.seen.CachedInputTokens),
			TotalTokens:       u.Total.TotalTokens - c.seen.TotalTokens,
			InputTokens:       max(0, u.Total.InputTokens-c.seen.InputTokens),
			OutputTokens:      max(0, u.Total.OutputTokens-c.seen.OutputTokens),
		}
	}
	c.seen = u.Total
	if turn == "" {
		return
	}
	if c.spent == nil {
		c.spent, c.before = map[string]tokenCount{}, map[string]tokenCount{}
	}
	was, begun := c.spent[turn]
	if !begun {
		c.before[turn] = tokenCount{InputTokens: max(0, u.Total.InputTokens-add.InputTokens), OutputTokens: max(0, u.Total.OutputTokens-add.OutputTokens)}
	}
	was.CachedInputTokens += add.CachedInputTokens
	was.TotalTokens += add.TotalTokens
	was.InputTokens += add.InputTokens
	was.OutputTokens += add.OutputTokens
	c.spent[turn] = was
}

// turnSpent is what a turn that has ended used, and what the thread had used
// before it. Turns run one at a time, so what is counted for any other is let
// go too.
func (c *Chat) turnSpent(turn string) (used, before tokenCount) {
	c.mu.Lock()
	defer c.mu.Unlock()
	used, before = c.spent[turn], c.before[turn]
	c.spent, c.before = nil, nil
	return used, before
}
