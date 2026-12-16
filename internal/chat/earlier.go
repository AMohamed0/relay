package chat

// Earlier is a conversation the person had with a provider before, in its
// own terminal or in Relay, as the provider's own records name it.
type Earlier struct {
	// ID is the provider's own name for the conversation, which it takes to
	// carry it on.
	ID string `json:"id"`
	// Title is the conversation's name, or how it began.
	Title string `json:"title"`
	// UpdatedMs is when it was last added to, in milliseconds since 1970.
	UpdatedMs int64 `json:"updatedMs"`
}

// Brief cuts a conversation's opening to one line that fits a list.
func Brief(text string) string {
	line := []rune{}
	space := false
	for _, r := range text {
		if r == '\n' || r == '\r' || r == '\t' || r == ' ' {
			space = len(line) > 0
			continue
		}
		if space {
			line = append(line, ' ')
			space = false
		}
		if line = append(line, r); len(line) >= 100 {
			return string(line) + "…"
		}
	}
	return string(line)
}
