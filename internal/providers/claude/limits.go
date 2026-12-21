package claude

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/usage"
)

// usageRequest is the ID of the request that asks a session's Claude Code
// for every limit of the plan after a turn. A rate_limit_event tells only of
// the 5-hour and weekly windows; get_usage also tells of the limits kept for
// one model, such as Fable's own weekly limit.
const usageRequest = "relay-usage"

// usageEvery bounds how often a session asks. Claude Code looks the limits
// up on the network for each ask.
const usageEvery = time.Minute

// askUsage asks Claude Code for its limits, unless it was asked within the
// last minute.
func (c *Chat) askUsage() {
	now := c.now()
	c.mu.Lock()
	recent := !c.usageAsked.IsZero() && now.Sub(c.usageAsked) < usageEvery
	if !recent {
		c.usageAsked = now
	}
	c.mu.Unlock()
	if recent {
		return
	}
	_ = c.write(map[string]any{"type": "control_request", "request_id": usageRequest, "request": map[string]string{"subtype": "get_usage"}})
}

// planWindow is one limit in Claude Code's answer to get_usage.
type planWindow struct {
	Used   *float64 `json:"utilization"`
	Resets string   `json:"resets_at"`
}

// planLimit is one entry of the list of limits in that answer.
type planLimit struct {
	Kind    string   `json:"kind"`
	Percent *float64 `json:"percent"`
	Precise *float64 `json:"percent_precise"`
	Resets  string   `json:"resets_at"`
	Key     string   `json:"scope_key"`
	Scope   *struct {
		Model *struct {
			Name string `json:"display_name"`
		} `json:"model"`
	} `json:"scope"`
}

// planLimits is the part of the answer to get_usage that says how much of
// each limit is used.
type planLimits struct {
	Five   *planWindow `json:"five_hour"`
	Week   *planWindow `json:"seven_day"`
	Opus   *planWindow `json:"seven_day_opus"`
	Sonnet *planWindow `json:"seven_day_sonnet"`
	// Limits is every limit, each with its kind. Claude Code 2.1.353 sends
	// it; earlier versions send only the fixed fields above.
	Limits []planLimit `json:"limits"`
}

// row is one limit as the /usage card and the stored readings show it.
type row struct {
	key, label, group string
	// used is the most exact share used Claude Code gave, and shown the
	// one its own /usage panel shows.
	used, shown float64
	resets      time.Time
}

// rows reads every limit Claude Code reported, from its list when it sent
// one and from its fixed fields otherwise. A limit kept for one model is
// grouped under that model's family, as usage.ModelGroup names it, so that
// it counts only for sessions on that model. Claude Code's own advice is to
// tell limits apart by kind and never by label, and it is followed here.
func (p planLimits) rows() []row {
	var out []row
	if len(p.Limits) > 0 {
		for _, l := range p.Limits {
			used := l.Precise
			if used == nil {
				used = l.Percent
			}
			if used == nil || *used < 0 || *used > 100 {
				continue
			}
			one := row{used: *used, shown: *used, resets: when(l.Resets)}
			if l.Percent != nil {
				one.shown = *l.Percent
			}
			switch l.Kind {
			case "session":
				one.key, one.label = usage.FiveHour, "5 hours"
			case "weekly_all":
				one.key, one.label = usage.Week, "Week"
			case "weekly_scoped":
				family := l.Key
				if family == "" && l.Scope != nil && l.Scope.Model != nil {
					family = l.Scope.Model.Name
				}
				if family = strings.TrimSpace(family); family == "" {
					continue
				}
				one.key, one.label, one.group = usage.Week, "Week", usage.FamilyGroup(family)
			default:
				continue
			}
			out = append(out, one)
		}
		return out
	}
	for _, w := range []struct {
		key, label, group string
		*planWindow
	}{{usage.FiveHour, "5 hours", "", p.Five}, {usage.Week, "Week", "", p.Week}, {usage.Week, "Week", usage.FamilyGroup("opus"), p.Opus}, {usage.Week, "Week", usage.FamilyGroup("sonnet"), p.Sonnet}} {
		if w.planWindow == nil || w.Used == nil || *w.Used < 0 || *w.Used > 100 {
			continue
		}
		out = append(out, row{key: w.key, label: w.label, group: w.group, used: *w.Used, shown: *w.Used, resets: when(w.Resets)})
	}
	return out
}

// when reads a reset time. Zero means Claude Code did not say.
func when(at string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return time.Time{}
	}
	return t
}

// planReadings reads the limits in Claude Code's answer to get_usage, taken
// at the given time.
func planReadings(raw json.RawMessage, read time.Time) []usage.Reading {
	var answer struct {
		Limits planLimits `json:"rate_limits"`
	}
	if json.Unmarshal(raw, &answer) != nil {
		return nil
	}
	var out []usage.Reading
	for _, r := range answer.Limits.rows() {
		out = append(out, usage.Reading{Provider: Provider, Account: usage.LocalAccount, Group: r.group, Key: r.key, Label: r.label,
			Left: 100 - r.used, Verified: true, Read: read, Reset: r.resets})
	}
	return out
}
