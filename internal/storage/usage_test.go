package storage

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/usage"
)

var usageNow = time.UnixMilli(1_797_165_000_000)

// reading is a fresh, verified limit of the Claude Code account on this machine.
func reading(key string, left float64, read time.Time) usage.Reading {
	return usage.Reading{Provider: "claude", Account: usage.LocalAccount, Key: key, Label: key,
		Left: left, Verified: true, Read: read, Reset: usageNow.Add(2 * time.Hour)}
}

func recordUsage(t *testing.T, s *Store, readings ...usage.Reading) {
	t.Helper()
	if err := s.RecordUsage(context.Background(), readings, usageNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
}

func storedUsage(t *testing.T, s *Store) map[string]usage.Reading {
	t.Helper()
	all, err := s.Usage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]usage.Reading{}
	for _, r := range all {
		out[r.Provider+"/"+r.Account+"/"+r.Group+"/"+r.Key] = r
	}
	if len(out) != len(all) {
		t.Fatalf("a limit is stored twice: %+v", all)
	}
	return out
}

func TestUsageComesBackAsItWasReported(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	if got := storedUsage(t, s); len(got) != 0 {
		t.Fatalf("a new database holds %+v", got)
	}
	week := usage.Reading{Provider: "antigravity", Account: usage.LocalAccount, Group: "Gemini Models", Key: usage.Week,
		Label: "Weekly Limit Remaining", Left: 25.120750069618225, Verified: true, Read: usageNow, Reset: usageNow.Add(90 * time.Hour)}
	// A window nobody has used yet has no reset time, and a count is no percentage.
	unused := usage.Reading{Provider: "antigravity", Account: usage.LocalAccount, Group: "Claude and GPT models", Key: usage.FiveHour,
		Label: "Five Hour Limit Remaining", Left: 100, Verified: true, Read: usageNow}
	count := usage.Reading{Provider: "codex", Account: "a1b2", Key: "requests", Label: "Requests", Left: 250, Read: usageNow}
	recordUsage(t, s, week, unused, count)

	got := storedUsage(t, s)
	for _, want := range []usage.Reading{week, unused, count} {
		r, ok := got[want.Provider+"/"+want.Account+"/"+want.Group+"/"+want.Key]
		if !ok || r.Label != want.Label || r.Left != want.Left || r.Verified != want.Verified ||
			!r.Read.Equal(want.Read) || !r.Reset.Equal(want.Reset) || r.Reset.IsZero() != want.Reset.IsZero() {
			t.Errorf("stored %+v, want %+v", r, want)
		}
	}
}

func TestAPartialUpdateLeavesTheOtherLimitsAndTheirTimesAlone(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	recordUsage(t, s, reading(usage.FiveHour, 62, usageNow), reading(usage.Week, 40, usageNow))
	// The next report carries only the 5-hour window.
	later := usageNow.Add(3 * time.Minute)
	recordUsage(t, s, reading(usage.FiveHour, 58, later))

	got := storedUsage(t, s)
	if five := got["claude/local//5h"]; five.Left != 58 || !five.Read.Equal(later) {
		t.Errorf("5-hour window = %+v, want the new reading", five)
	}
	if week := got["claude/local//week"]; week.Left != 40 || !week.Read.Equal(usageNow) {
		t.Errorf("week = %+v, want it untouched, still read at the earlier time", week)
	}
	// So the week goes stale on its own clock, not on the 5-hour window's.
	at := usageNow.Add(11 * time.Minute)
	if state := usage.StateOf(got["claude/local//week"], at); state != usage.Stale {
		t.Errorf("week is %q eleven minutes after it was read, want it stale", state)
	}
	if state := usage.StateOf(got["claude/local//5h"], at); state != usage.Available {
		t.Errorf("5-hour window is %q eight minutes after it was read, want it available", state)
	}
}

// A reading that arrives late cannot undo a newer one.
func TestALateReadingCannotUndoANewerOne(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	recordUsage(t, s, reading(usage.Week, 40, usageNow.Add(time.Second)))
	recordUsage(t, s, reading(usage.Week, 55, usageNow))
	// One taken at the very same moment does not replace it either.
	recordUsage(t, s, reading(usage.Week, 70, usageNow.Add(time.Second)))

	if week := storedUsage(t, s)["claude/local//week"]; week.Left != 40 || !week.Read.Equal(usageNow.Add(time.Second)) {
		t.Errorf("week = %+v, want the newer reading kept", week)
	}
	history, err := s.UsageHistory(context.Background(), "claude", time.Time{})
	if err != nil || len(history) != 1 || history[0].Left != 40 {
		t.Errorf("history = %+v, %v; want only the reading that was kept", history, err)
	}
}

func TestHistoryGrowsOnlyWhenALimitMoves(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	minute := func(n int) time.Time { return usageNow.Add(time.Duration(n) * time.Minute) }
	recordUsage(t, s, reading(usage.Week, 40, minute(0)), reading(usage.FiveHour, 62, minute(0)))
	// Claude Code repeats itself after every message.
	for n := 1; n <= 5; n++ {
		recordUsage(t, s, reading(usage.Week, 40, minute(n)), reading(usage.FiveHour, 62, minute(n)))
	}
	recordUsage(t, s, reading(usage.Week, 39, minute(6)), reading(usage.FiveHour, 62, minute(6)))
	// The same amount in a new reset period is a new entry.
	next := reading(usage.FiveHour, 62, minute(7))
	next.Reset = next.Reset.Add(5 * time.Hour)
	recordUsage(t, s, next)
	recordUsage(t, s, usage.Reading{Provider: "codex", Account: "a1b2", Key: usage.Week, Label: "Week", Left: 85, Verified: true, Read: minute(7)})

	history, err := s.UsageHistory(context.Background(), "claude", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range history {
		if h.Provider != "claude" || h.Account != usage.LocalAccount || h.Label != h.Key || !h.Verified {
			t.Errorf("entry %+v, want Claude Code's own limit with its name", h)
		}
		got = append(got, h.Key+" "+h.Read.Sub(usageNow).String())
	}
	want := []string{"week 0s", "5h 0s", "week 6m0s", "5h 7m0s"}
	if len(got) != len(want) {
		t.Fatalf("history = %v, want %v", got, want)
	}
	for i := range want {
		// The first two were stored together, so only their order may differ.
		if got[i] != want[i] && (i >= 2 || got[i] != want[1-i]) {
			t.Fatalf("history = %v, want %v", got, want)
		}
	}
	if history[2].Left != 39 || !history[3].Reset.Equal(next.Reset) {
		t.Errorf("history = %+v, want the new amount and then the new reset period", history[2:])
	}
	recent, err := s.UsageHistory(context.Background(), "claude", minute(6))
	if err != nil || len(recent) != 2 {
		t.Errorf("history since the sixth minute = %+v, %v; want the last two entries", recent, err)
	}
	// The latest reading still says when the limit was last seen.
	if week := storedUsage(t, s)["claude/local//week"]; !week.Read.Equal(minute(6)) {
		t.Errorf("week last read at %v, want the sixth minute", week.Read)
	}
}

func TestUsageThatCannotBeTrustedIsNotStored(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	ctx := context.Background()
	good := reading(usage.FiveHour, 62, usageNow)
	over := reading(usage.Week, 101, usageNow)
	ahead := reading(usage.Week, 40, usageNow.Add(2*time.Minute))
	for name, report := range map[string][]usage.Reading{
		"more than all of it left": {good, over},
		"read in the future":       {good, ahead},
		"the same limit twice":     {good, reading(usage.Week, 40, usageNow), reading(usage.Week, 41, usageNow)},
	} {
		if err := s.RecordUsage(ctx, report, usageNow); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A report is taken whole or not at all.
	if got := storedUsage(t, s); len(got) != 0 {
		t.Errorf("stored %+v from reports that were refused", got)
	}
	if err := s.RecordUsage(ctx, nil, usageNow); err != nil {
		t.Errorf("a report with no limits: %v", err)
	}
}

func TestReportersRecordingUsageTogetherLoseNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.db")
	open(t, path)
	const reporters, each = 8, 25
	var wg sync.WaitGroup
	for r := range reporters {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Each status line run is its own process with its own connection.
			store, err := Open(context.Background(), path)
			if err != nil {
				t.Error(err)
				return
			}
			defer store.Close()
			for i := range each {
				// Every report has its own time and amount, and they all
				// describe the same two limits.
				n := r*each + i
				read := usageNow.Add(time.Duration(n) * time.Second)
				err := store.RecordUsage(context.Background(),
					[]usage.Reading{reading(usage.FiveHour, float64(n%100), read), reading(usage.Week, float64(n%100), read)},
					usageNow.Add(time.Hour))
				if err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	s := open(t, path)
	last := reporters*each - 1
	for key, r := range storedUsage(t, s) {
		if !r.Read.Equal(usageNow.Add(time.Duration(last)*time.Second)) || r.Left != float64(last%100) {
			t.Errorf("%s = %+v, want the newest of the %d reports", key, r, reporters*each)
		}
	}
	// Whatever order they arrived in, nothing was stored after a newer reading.
	rows, err := s.db.Query("SELECT key, read_ms FROM usage_history ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	newest := map[string]int64{}
	for rows.Next() {
		var key string
		var read int64
		if err := rows.Scan(&key, &read); err != nil {
			t.Fatal(err)
		}
		if read <= newest[key] {
			t.Fatalf("%s: a reading from %d was stored after one from %d", key, read, newest[key])
		}
		newest[key] = read
	}
	if err := rows.Err(); err != nil || len(newest) != 2 {
		t.Fatalf("history covers %d limits, %v; want both", len(newest), err)
	}
}

func TestAnOlderDatabaseGainsUsageAndKeepsItsSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.db")
	ctx := context.Background()
	// The database as the Relay before usage readings left it.
	all := migrations
	migrations = all[:slices.IndexFunc(all, func(m string) bool { return strings.Contains(m, "usage_readings") })]
	old, err := Open(ctx, path)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	if err := old.CreateWorkspace(ctx, Workspace{ID: "w-1", Name: "relay", Path: "/work/relay", Created: usageNow}); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Usage(ctx); err == nil {
		t.Fatal("the older database already had usage readings")
	}
	old.Close()

	s := open(t, path)
	recordUsage(t, s, reading(usage.Week, 40, usageNow))
	if got := storedUsage(t, s); len(got) != 1 {
		t.Errorf("usage = %+v, want the one reading", got)
	}
	if workspaces, err := s.Workspaces(ctx); err != nil || len(workspaces) != 1 || workspaces[0].ID != "w-1" {
		t.Errorf("workspaces = %+v, %v; want the one from before", workspaces, err)
	}
}

// Claude Code told of a window's end and, in the same second, of the same
// window without it. The end is kept until the window is over or another begins.
func TestAResetTimeLeftOutOfALaterReadingIsKept(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 22, 7, 33, 0, 0, time.UTC)
	end := at.Add(5 * time.Hour)
	for _, one := range []struct {
		name  string
		left  float64
		reset time.Time
		read  time.Time
		want  time.Time
	}{
		{"told", 100, end, at, end},
		{"left out", 100, time.Time{}, at.Add(time.Second), end},
		{"left out, with more used", 90, time.Time{}, at.Add(time.Minute), end},
		{"another window", 100, time.Time{}, at.Add(time.Hour), time.Time{}},
		{"told again", 80, end, at.Add(2 * time.Hour), end},
		{"over", 70, time.Time{}, end.Add(time.Minute), time.Time{}},
	} {
		r := usage.Reading{Provider: "claude", Account: usage.LocalAccount, Key: usage.FiveHour, Label: "5 hours", Left: one.left, Verified: true, Reset: one.reset, Read: one.read}
		if err := s.RecordUsage(ctx, []usage.Reading{r}, one.read); err != nil {
			t.Fatal(err)
		}
		got, err := s.Usage(ctx)
		if err != nil || len(got) != 1 || !got[0].Reset.Equal(one.want) || got[0].Left != one.left {
			t.Errorf("%s: stored %+v, %v; want the reset at %v", one.name, got, err, one.want)
		}
	}
}
