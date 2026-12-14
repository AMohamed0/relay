package claude

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/AMohamed0/relay/internal/usage"
)

// StatusLine is what Relay takes from the JSON Claude Code hands a status
// line command.
type StatusLine struct {
	// Model is the model's display name. Relay prints it back as the line.
	Model string
	// Readings are the subscription limits, when Claude Code sent any.
	Readings []usage.Reading
}

// ParseStatusLine reads the JSON Claude Code gives a status line command on
// its standard input, received at the given time.
//
// The fields are taken from the documentation, not captured from a session:
// https://code.claude.com/docs/en/statusline names rate_limits.five_hour and
// rate_limits.seven_day, each with used_percentage from 0 to 100 and
// resets_at in seconds since 1970. The names are present in Claude Code
// 2.1.346, but no payload of that version was recorded.
//
// rate_limits is there only for a subscription account, and only after the
// session's first answer from the model, and either window may be missing.
// A payload without it is no failure: it carries no readings. The payload
// does not name the account, so readings are filed under usage.LocalAccount.
//
// context_window in the same payload says how full the conversation is. That
// is not an allowance and is not read. Neither is rate_limits.spend_limit, a
// spending cap set by an organisation's gateway.
func ParseStatusLine(payload []byte, read time.Time) (StatusLine, error) {
	type window struct {
		Used   *float64 `json:"used_percentage"`
		Resets *float64 `json:"resets_at"`
	}
	var status struct {
		Model struct {
			Name string `json:"display_name"`
		} `json:"model"`
		Limits struct {
			FiveHour *window `json:"five_hour"`
			SevenDay *window `json:"seven_day"`
		} `json:"rate_limits"`
	}
	if err := json.Unmarshal(payload, &status); err != nil {
		return StatusLine{}, fmt.Errorf("claude: malformed status line payload: %w", err)
	}
	line := StatusLine{Model: status.Model.Name}
	for _, limit := range []struct {
		key, label string
		*window
	}{{usage.FiveHour, "5 hours", status.Limits.FiveHour}, {usage.Week, "Week", status.Limits.SevenDay}} {
		if limit.window == nil {
			continue
		}
		if limit.Used == nil || *limit.Used < 0 || *limit.Used > 100 {
			return StatusLine{Model: line.Model}, fmt.Errorf("claude: the status line has no usable amount for %s", limit.key)
		}
		r := usage.Reading{Provider: Provider, Account: usage.LocalAccount, Key: limit.key, Label: limit.label,
			Left: 100 - *limit.Used, Verified: true, Read: read}
		if limit.Resets != nil {
			r.Reset = time.UnixMilli(int64(*limit.Resets * 1000))
		}
		line.Readings = append(line.Readings, r)
	}
	return line, nil
}
