package desktop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/providers/antigravity"
	"github.com/AMohamed0/relay/internal/providers/claude"
	"github.com/AMohamed0/relay/internal/providers/codex"
	"github.com/AMohamed0/relay/internal/usage"
)

// Allowance is where one provider's subscription allowance stands for one
// model group, decided by the rules in internal/usage and worded for the
// window. The window draws it as it comes and decides nothing itself.
type Allowance struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
	// Group is the model group these limits cover. Empty means every model.
	Group string `json:"group"`
	// Known means a verified, current reading is in charge. Without one the
	// window shows Why and no percentage.
	Known bool `json:"known"`
	// State is the state of the limit in charge, in the words of
	// internal/usage. Unknown means no reading can be acted on.
	State string `json:"state"`
	// Left is what is left of the limit in charge, such as "41%".
	Left string `json:"left"`
	// Percent is the same amount as a number, for the ring.
	Percent float64 `json:"percent"`
	// Limit and Label name the limit in charge: "Weekly limit" and "Week".
	Limit string `json:"limit"`
	Label string `json:"label"`
	// Blocked means a verified limit is used up.
	Blocked bool `json:"blocked"`
	// Tone is how the card is coloured: blocked, low or not at all.
	Tone string `json:"tone"`
	// Why says in a sentence which limit decides, or why none does.
	Why string `json:"why"`
	// Read says when the limit in charge was read, such as "Read 2m ago".
	// With none in charge it says when anything was last read.
	Read string `json:"read"`
	// Limits are every limit that applies to this group, the two windows
	// every provider has first.
	Limits []Limit `json:"limits"`
}

// Limit is one limit of an allowance, ready to draw as a row.
type Limit struct {
	Key string `json:"key"`
	// Group is the model group the limit covers. Empty means every model.
	Group string `json:"group"`
	// Label is the short name beside the meter, and Title the full one.
	Label string `json:"label"`
	Title string `json:"title"`
	// Left is the amount: a percentage such as "62%" when Verified, a bare
	// count otherwise. It is empty once the limit's window has ended.
	Left     string `json:"left"`
	Verified bool   `json:"verified"`
	// Meter says whether the amount can be drawn on a scale of 100, and Fill
	// how much of it to fill.
	Meter bool    `json:"meter"`
	Fill  float64 `json:"fill"`
	// State is what the reading means now, in the words of internal/usage.
	State string `json:"state"`
	// Role is the limit's part in the allowance: In charge, Blocking, On
	// hold, or the reason it has no part, such as Stale.
	Role string `json:"role"`
	// Tone is how the row is coloured: hit, hold, low, off or not at all. A
	// reading that cannot be acted on is always off.
	Tone string `json:"tone"`
	// Reset is the time until the limit refills, such as "1h 34m".
	Reset string `json:"reset"`
	// Note stands beside the amount in a row: the time until the reset, or
	// why the row is not in use.
	Note string `json:"note"`
	// Read is how long ago the provider reported this, such as "2m ago".
	Read string `json:"read"`
	// Source is how the reading reached Relay.
	Source string `json:"source"`

	// name is the limit's name in a sentence, left the exact amount, age how
	// long ago it was read and charge whether this is the limit in charge.
	// They are for wording only.
	name   string
	left   float64
	age    time.Duration
	charge bool
}

// History is how the providers' limits of one kind have moved, sampled at
// even steps for the chart.
type History struct {
	// Times labels each sample, oldest first.
	Times []string `json:"times"`
	Lines []Line   `json:"lines"`
	// Updated says when the newest reading on the chart was taken, such as
	// "Updated 2m ago". It is empty when there is none.
	Updated string `json:"updated"`
}

// Line is one limit's samples.
type Line struct {
	Provider string `json:"provider"`
	// Name is the provider's name, with the model group for a limit that
	// covers only one.
	Name string `json:"name"`
	// Points has one entry for each of the history's times.
	Points []Point `json:"points"`
}

// Point is what Relay had last read at one sample's time.
type Point struct {
	// Left is the percentage left. Nil means there is nothing to show: no
	// reading yet, one whose window had ended, or none taken lately.
	Left *float64 `json:"left"`
	// Opens means the reading before this one belonged to a window that had
	// already reset, so no line is drawn between the two.
	Opens bool `json:"opens"`
}

// Reader asks a provider's own tool what is left of its limits. executable is
// the absolute path to that tool.
type Reader func(ctx context.Context, executable string) ([]usage.Reading, error)

// Readers are the providers Relay asks itself, by provider ID. Claude Code is
// not among them: it tells of its limits while a session of its own is at
// work, and that session's host stores them.
var Readers = map[string]Reader{codex.Provider: codex.Usage, antigravity.Provider: antigravity.Usage}

const (
	// refreshEvery is how often the providers are asked while the app is open.
	refreshEvery = 5 * time.Minute
	// readWait bounds one question to a provider's tool.
	readWait = 30 * time.Second
)

// sources says how each provider's readings reach Relay.
var sources = map[string]string{claude.Provider: "Session", codex.Provider: "App server", antigravity.Provider: "CLI"}

// Usage is what the window may ask about subscription limits.
type Usage struct {
	Backend *Backend
}

// List returns every provider's allowance as it stands now. The window asks
// once when it opens and follows UsageChanged from then on.
func (u *Usage) List(ctx context.Context) ([]Allowance, error) {
	return u.Backend.allowances(ctx, time.Now())
}

// History returns the samples for the chart of one kind of limit: the 5-hour
// windows over the last five hours, or the weekly limits over the last week.
func (u *Usage) History(ctx context.Context, key string) (History, error) {
	now := time.Now()
	step, count, ok := sampling(key)
	if !ok {
		return History{}, fmt.Errorf("desktop: usage history: there is no chart for the limit %q", key)
	}
	current, err := u.Backend.Store.Usage(ctx)
	if err != nil {
		return History{}, fmt.Errorf("desktop: usage history: %w", err)
	}
	// A reading from before the chart begins may still have been the latest
	// one at its first samples, so the search goes back twice as far.
	since := now.Add(-2 * time.Duration(count) * step)
	var past []usage.Reading
	for _, entry := range catalogue {
		rows, err := u.Backend.Store.UsageHistory(ctx, entry.ID, since)
		if err != nil {
			return History{}, fmt.Errorf("desktop: usage history: %w", err)
		}
		past = append(past, rows...)
	}
	return history(current, past, key, now), nil
}

// TellUsage sends the window every provider's allowance as it stands now. The
// app calls it when a session's host says it stored limits.
func TellUsage(ctx context.Context, b *Backend) error {
	all, err := b.allowances(ctx, time.Now())
	if err != nil {
		return err
	}
	b.Emit(UsageChanged, all)
	return nil
}

// RefreshUsage asks each installed provider that has a reader for its limits,
// stores what it says and tells the window. A provider that cannot be read
// does not hold up the others: what went wrong comes back once all are done.
func RefreshUsage(ctx context.Context, b *Backend, readers map[string]Reader) error {
	var problems []error
	for _, entry := range catalogue {
		read, ok := readers[entry.ID]
		if !ok {
			continue
		}
		executable, err := b.Launcher.Executable(entry.program)
		if err != nil {
			continue
		}
		asking, cancel := context.WithTimeout(ctx, readWait)
		readings, err := read(asking, executable)
		cancel()
		if err == nil {
			err = b.Store.RecordUsage(ctx, readings, time.Now())
		}
		b.unread.Store(entry.ID, err != nil)
		if err != nil {
			problems = append(problems, fmt.Errorf("desktop: refresh %s's limits: %w", entry.Name, err))
		}
	}
	told := TellUsage(ctx, b)
	if b.Read != nil {
		b.Read()
	}
	return errors.Join(append(problems, told)...)
}

// WatchUsage keeps the window's limits current until the context ends. It
// asks the providers when it starts and every five minutes after. What a
// reading means also changes with time alone, as it goes stale or its reset
// passes, so the window is told every minute as well. failed hears of each
// thing that went wrong, and the watch carries on.
//
// It is a function and not a method so that the window cannot call it.
func WatchUsage(ctx context.Context, b *Backend, readers map[string]Reader, failed func(error)) {
	report := func(err error) {
		if err != nil && ctx.Err() == nil {
			failed(err)
		}
	}
	refresh := time.NewTicker(refreshEvery)
	defer refresh.Stop()
	minute := time.NewTicker(time.Minute)
	defer minute.Stop()
	report(RefreshUsage(ctx, b, readers))
	for {
		select {
		case <-ctx.Done():
			return
		case <-refresh.C:
			report(RefreshUsage(ctx, b, readers))
		case <-minute.C:
			report(TellUsage(ctx, b))
		}
	}
}

// allowances reads the stored limits and words them for the window.
func (b *Backend) allowances(ctx context.Context, now time.Time) ([]Allowance, error) {
	readings, err := b.Store.Usage(ctx)
	if err != nil {
		return nil, fmt.Errorf("desktop: usage: %w", err)
	}
	missing, unread := map[string]bool{}, map[string]bool{}
	for _, entry := range catalogue {
		_, err := b.Launcher.Executable(entry.program)
		missing[entry.ID] = err != nil
		failed, _ := b.unread.Load(entry.ID)
		unread[entry.ID] = failed == true
	}
	return allowances(readings, now, missing, unread), nil
}

// allowances words the standings of every provider Relay knows, in the order
// the window lists them. A provider nobody has read yet still gets an entry,
// which says so. missing names the providers that are not installed, and
// unread those Relay last tried to read and could not.
func allowances(readings []usage.Reading, now time.Time, missing, unread map[string]bool) []Allowance {
	standings := usage.Standings(readings, now)
	out := []Allowance{}
	for _, entry := range catalogue {
		blank := Allowance{Provider: entry.ID, Name: entry.Name, State: string(usage.Unknown), Limits: []Limit{}}
		found := false
		for _, standing := range standings {
			if standing.Provider != entry.ID {
				continue
			}
			found = true
			one := blank
			one.Group = standing.Group
			one.Limits = limits(readings, standing, now)
			word(&one, standing, now, unread[entry.ID])
			out = append(out, one)
		}
		if found {
			continue
		}
		switch {
		case missing[entry.ID]:
			blank.Why = entry.Name + " is not installed on this Mac."
		case unread[entry.ID]:
			blank.Why = "Relay could not read " + entry.Name + "'s limits. It asks again every 5 minutes."
		case entry.ID == claude.Provider:
			blank.Why = "No reading yet. Claude Code reports its limits after its first answer in a session."
		default:
			blank.Why = "No reading yet. Relay asks " + entry.Name + " when it opens and every 5 minutes."
		}
		out = append(out, blank)
	}
	return out
}

// limits words every limit that applies to a standing's model group: the
// provider's limits for every model and those for the group itself.
func limits(readings []usage.Reading, standing usage.Standing, now time.Time) []Limit {
	var apply []usage.Reading
	for _, r := range readings {
		if r.Provider == standing.Provider && r.Account == standing.Account && (r.Group == "" || r.Group == standing.Group) {
			apply = append(apply, r)
		}
	}
	rank := func(key string) int {
		switch key {
		case usage.FiveHour:
			return 0
		case usage.Week:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(apply, func(a, b usage.Reading) int {
		return cmp.Or(cmp.Compare(rank(a.Key), rank(b.Key)), cmp.Compare(a.Group, b.Group), cmp.Compare(a.Key, b.Key))
	})
	out := []Limit{}
	for _, r := range apply {
		// The rules are asked about this reading on its own: whether it can be
		// acted on at all, and what it would mean if it were the only limit.
		alone := usage.InCharge([]usage.Reading{r}, now, r.Provider, r.Account, r.Group)
		state := usage.StateOf(r, now)
		label, name := names(r)
		one := Limit{Key: r.Key, Group: r.Group, Label: label, Title: capital(name), Verified: r.Verified, State: string(state),
			Read: ago(now.Sub(r.Read)), Source: sources[r.Provider], name: name, left: r.Left, age: now.Sub(r.Read)}
		if r.Group != "" {
			one.Title = r.Group + " · " + one.Title
		}
		switch {
		case state == usage.Expired:
			one.Reset = "Passed"
		case r.Reset.IsZero() && r.Verified && r.Left >= 100:
			// The window runs from its first use, so it has no end yet.
			one.Reset = "Not started"
		case r.Reset.IsZero():
			one.Reset = "Unknown"
		default:
			one.Reset = span(r.Reset.Sub(now))
		}
		one.Note = strings.ToLower(one.Reset)
		if one.Reset == "Not started" {
			one.Note = "unused"
		}
		// A reading whose window has ended says nothing about the new one.
		if state != usage.Expired {
			one.Left = strconv.FormatFloat(r.Left, 'f', -1, 64)
			if r.Verified {
				one.Left, one.Meter, one.Fill = percent(r.Left), true, whole(r.Left)
			}
		}
		one.charge = standing.Limit != nil && standing.Limit.Group == r.Group && standing.Limit.Key == r.Key
		switch {
		case alone.Limit == nil:
			// Stale, expired and count-only readings take no part. They are
			// shown as what they are and never coloured as low or used up.
			one.Tone, one.Role = "off", "Count only"
			if state == usage.Expired || state == usage.Stale {
				one.Role = string(state)
			}
			one.Note = strings.ToLower(one.Role)
		case alone.Blocked:
			one.Tone, one.Role = "hit", "Blocking"
		case standing.Blocked:
			one.Tone, one.Role, one.Note = "hold", "On hold", "on hold"
		default:
			if alone.State == usage.Low || alone.State == usage.Prepare {
				one.Tone = "low"
			}
			if one.charge {
				one.Role = "In charge"
			}
		}
		out = append(out, one)
	}
	return out
}

// word fills in what the window says about a standing as a whole.
func word(a *Allowance, standing usage.Standing, now time.Time, unread bool) {
	a.State, a.Blocked = string(standing.State), standing.Blocked
	charge := standing.Limit
	if charge == nil {
		newest := slices.MinFunc(a.Limits, func(x, y Limit) int { return cmp.Compare(x.age, y.age) })
		a.Read = "Last read " + ago(newest.age)
		stale := !slices.ContainsFunc(a.Limits, func(one Limit) bool { return one.State != string(usage.Stale) })
		switch {
		case unread:
			a.Why = "Relay could not read " + a.Name + "'s limits. It asks again every 5 minutes."
		case stale && a.Provider == claude.Provider:
			// The common case: a session that has been quiet for a while.
			a.Why = "These readings are too old to act on. Claude Code reports again with its next answer."
		case stale:
			a.Why = "These readings are too old to act on. Relay asks " + a.Name + " again every 5 minutes."
		default:
			a.Why = "No current reading. Relay does not act on readings that are stale, expired or not percentages."
		}
		return
	}
	label, name := names(*charge)
	a.Known, a.Left, a.Percent, a.Label, a.Limit = true, percent(charge.Left), whole(charge.Left), label, capital(name)
	a.Read = "Read " + ago(now.Sub(charge.Read))
	// The other limits that count, the ones on hold among them, and whether
	// any has exactly as much left as the limit in charge.
	var others, held []Limit
	level := false
	for _, one := range a.Limits {
		if one.charge || one.Tone == "off" {
			continue
		}
		others = append(others, one)
		level = level || one.left == charge.Left
		if one.Tone == "hold" {
			held = append(held, one)
		}
	}
	switch {
	case standing.Blocked:
		a.Tone = "blocked"
		a.Why = "Blocked by the " + name + "."
		if standing.BackAt.IsZero() {
			a.Why += " " + a.Name + " did not say when it resets."
		} else {
			a.Why += " It resets in " + span(standing.BackAt.Sub(now)) + "."
		}
		if len(held) == 1 {
			a.Why += " The " + held[0].name + " still has " + held[0].Left + ", but it cannot be used."
		} else if len(held) > 1 {
			a.Why += " The other limits still have some left, but they cannot be used."
		}
	case standing.State == usage.Prepare:
		a.Tone = "low"
		a.Why = "The " + name + " is in charge and almost used up."
	case standing.State == usage.Low:
		a.Tone = "low"
		a.Why = "The " + name + " is in charge and running low."
	case len(others) == 0:
		a.Why = "The " + name + " is the only limit with a current reading."
	case level:
		a.Why = "The " + name + " is in charge: no limit has less left."
	default:
		a.Why = "The " + name + " is in charge: it has the least left."
	}
}

// names returns a limit's short label and its name in a sentence. The two
// windows every provider has are named the same whichever provider reported them.
func names(r usage.Reading) (label, name string) {
	switch r.Key {
	case usage.FiveHour:
		return "5-hour", "5-hour window"
	case usage.Week:
		return "Week", "weekly limit"
	}
	return r.Label, r.Label + " limit"
}

// capital starts a name with a capital letter, for where it stands alone.
func capital(name string) string {
	return strings.ToUpper(name[:1]) + name[1:]
}

// whole rounds a percentage to a whole number, as the window shows it. An
// amount that is not zero never rounds down to zero: a limit with something
// left must not look used up.
func whole(left float64) float64 {
	if left > 0 && left < 1 {
		return 1
	}
	return math.Round(left)
}

func percent(left float64) string {
	return strconv.Itoa(int(whole(left))) + "%"
}

// span writes a length of time the way the design does: 45m, 1h 34m, 2d 4h.
func span(d time.Duration) string {
	minutes := int(d / time.Minute)
	switch {
	case minutes < 1:
		return "<1m"
	case minutes < 60:
		return fmt.Sprintf("%dm", minutes)
	case minutes < 1440:
		return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
	}
	return fmt.Sprintf("%dd %dh", minutes/1440, minutes%1440/60)
}

// ago says how long ago something was read.
func ago(d time.Duration) string {
	if d < time.Minute {
		return "just now"
	}
	return span(d) + " ago"
}

// sampling says how the chart for one kind of limit is sampled: every
// quarter of an hour over five hours, or every day over a week.
func sampling(key string) (step time.Duration, count int, ok bool) {
	switch key {
	case usage.FiveHour:
		return 15 * time.Minute, 21, true
	case usage.Week:
		return 24 * time.Hour, 8, true
	}
	return 0, 0, false
}

// history samples each provider's limit of one kind. current holds the latest
// reading of every limit, and past the readings that first showed a new
// amount or reset time, oldest first.
//
// A sample is the last reading taken at or before its time. A reading is
// carried until the next one differs, but never past the end of its own
// window, and the latest one never past the last time the provider was heard.
// Only verified percentages are drawn.
func history(current, past []usage.Reading, key string, now time.Time) History {
	step, count, _ := sampling(key)
	at := func(i int) time.Time { return now.Add(-time.Duration(count-1-i) * step) }
	out := History{Times: make([]string, count), Lines: []Line{}}
	for i := range count {
		switch {
		case i == count-1 && key == usage.FiveHour:
			out.Times[i] = "Now"
		case i == count-1:
			out.Times[i] = "Today"
		case key == usage.FiveHour:
			out.Times[i] = at(i).Format("15:04")
		case i == 0:
			out.Times[i] = "7 days ago"
		default:
			out.Times[i] = at(i).Format("Mon")
		}
	}
	// The account each provider reported most recently is the one in use.
	var newest time.Time
	account := map[string]string{}
	for _, standing := range usage.Standings(current, now) {
		account[standing.Provider] = standing.Account
	}
	for _, entry := range catalogue {
		for _, latest := range current {
			if latest.Provider != entry.ID || latest.Account != account[entry.ID] || latest.Key != key {
				continue
			}
			if latest.Read.After(newest) {
				newest = latest.Read
			}
			line := Line{Provider: entry.ID, Name: entry.Name, Points: make([]Point, count)}
			if latest.Group != "" {
				line.Name += " · " + latest.Group
			}
			var rows []usage.Reading
			for _, r := range past {
				if r.Provider == latest.Provider && r.Account == latest.Account && r.Group == latest.Group && r.Key == key {
					rows = append(rows, r)
				}
			}
			// With nothing new in all that time, the latest reading is one
			// the provider has repeated since before the search began.
			if len(rows) == 0 {
				first := latest
				first.Read = time.Time{}
				rows = []usage.Reading{first}
			}
			var shown *usage.Reading
			for i := range count {
				// The reading in force at this sample is the last one taken by then.
				next := 0
				for next < len(rows) && !rows[next].Read.After(at(i)) {
					next++
				}
				if next == 0 {
					continue
				}
				r := &rows[next-1]
				unheard := next == len(rows) && !latest.Read.After(at(i).Add(-step))
				if unheard || !r.Verified || usage.StateOf(*r, at(i)) == usage.Expired {
					continue
				}
				left := whole(r.Left)
				line.Points[i].Left = &left
				line.Points[i].Opens = shown != nil && shown != r && !shown.Reset.IsZero() && !shown.Reset.After(r.Read)
				shown = r
			}
			out.Lines = append(out.Lines, line)
		}
	}
	if !newest.IsZero() {
		out.Updated = "Updated " + ago(now.Sub(newest))
	}
	return out
}
