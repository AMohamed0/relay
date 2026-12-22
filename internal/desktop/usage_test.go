package desktop

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/usage"
)

// limitsNow is a fixed afternoon, so the chart's clock labels can be checked.
var limitsNow = time.Date(2026, time.December, 14, 15, 30, 0, 0, time.UTC)

// limit is a verified reading taken just now of a limit that covers every model.
func limit(provider, key string, left float64, resetIn time.Duration) usage.Reading {
	r := usage.Reading{Provider: provider, Account: usage.LocalAccount, Key: key, Label: key, Left: left, Verified: true, Read: limitsNow}
	if resetIn != 0 {
		r.Reset = limitsNow.Add(resetIn)
	}
	return r
}

// allowanceOf picks one provider's allowance for one model group.
func allowanceOf(t *testing.T, all []Allowance, provider, group string) Allowance {
	t.Helper()
	for _, one := range all {
		if one.Provider == provider && one.Group == group {
			return one
		}
	}
	t.Fatalf("no allowance for %s %q in %+v", provider, group, all)
	return Allowance{}
}

// row describes a limit as the window draws it.
func row(l Limit) string {
	return strings.Join([]string{l.Label, l.Left, l.Note, l.Role, l.Tone}, "|")
}

func TestAUsedUpLimitBlocksAndHoldsTheOthers(t *testing.T) {
	readings := []usage.Reading{
		limit("claude", usage.FiveHour, 62, 94*time.Minute),
		limit("claude", usage.Week, 0, 52*time.Hour),
	}
	got := allowanceOf(t, allowances(readings, limitsNow, nil, nil), "claude", "")
	if !got.Known || !got.Blocked || got.Tone != "blocked" || got.Left != "0%" || got.Percent != 0 || got.Limit != "Weekly limit" || got.Label != "Week" || got.Read != "Read just now" {
		t.Errorf("allowance = %+v, want the weekly limit in charge, blocked at 0%%", got)
	}
	if want := "Blocked by the weekly limit. It resets in 2d 4h. The 5-hour window still has 62%, but it cannot be used."; got.Why != want {
		t.Errorf("why = %q, want %q", got.Why, want)
	}
	if len(got.Limits) != 2 || row(got.Limits[0]) != "5-hour|62%|on hold|On hold|hold" || row(got.Limits[1]) != "Week|0%|2d 4h|Blocking|hit" {
		t.Errorf("limits = %+v, want the 5-hour window on hold and the week blocking", got.Limits)
	}
	if hold := got.Limits[0]; hold.Reset != "1h 34m" || hold.Fill != 62 || !hold.Meter || hold.Title != "5-hour window" || hold.Source != "Session" {
		t.Errorf("the limit on hold = %+v, want its own reset time and amount kept", hold)
	}

	// With both used up the provider is back at the later reset.
	readings[0].Left = 0
	both := allowanceOf(t, allowances(readings, limitsNow, nil, nil), "claude", "")
	if both.Why != "Blocked by the weekly limit. It resets in 2d 4h." || both.Limits[0].Role != "Blocking" || both.Limits[1].Role != "Blocking" {
		t.Errorf("with both used up: %q, %+v", both.Why, both.Limits)
	}
	// A used-up limit that gave no reset time is never given one.
	readings[1].Reset = time.Time{}
	unknown := allowanceOf(t, allowances(readings, limitsNow, nil, nil), "claude", "")
	if unknown.Why != "Blocked by the weekly limit. Claude Code did not say when it resets." || unknown.Limits[1].Reset != "Unknown" {
		t.Errorf("with no reset time: %q, %+v", unknown.Why, unknown.Limits[1])
	}
}

func TestTheLimitWithTheLeastLeftIsInChargeAndWarnsWhenLow(t *testing.T) {
	readings := []usage.Reading{
		limit("codex", usage.FiveHour, 8, 3*time.Hour),
		limit("codex", usage.Week, 40.4, 100*time.Hour),
	}
	low := allowanceOf(t, allowances(readings, limitsNow, nil, nil), "codex", "")
	if low.Tone != "low" || low.Blocked || low.Left != "8%" || low.Limit != "5-hour window" || low.Why != "The 5-hour window is in charge and running low." {
		t.Errorf("at 8%%: %+v", low)
	}
	if row(low.Limits[0]) != "5-hour|8%|3h 0m|In charge|low" || row(low.Limits[1]) != "Week|40%|4d 4h||" || low.Limits[0].Source != "App server" {
		t.Errorf("limits = %+v", low.Limits)
	}
	readings[0].Left = 3
	if almost := allowanceOf(t, allowances(readings, limitsNow, nil, nil), "codex", ""); almost.Tone != "low" || almost.Why != "The 5-hour window is in charge and almost used up." {
		t.Errorf("at 3%%: %+v", almost)
	}
	readings[0].Left = 71
	clear := allowanceOf(t, allowances(readings, limitsNow, nil, nil), "codex", "")
	if clear.Tone != "" || clear.Left != "40%" || clear.Why != "The weekly limit is in charge: it has the least left." || clear.Limits[1].Role != "In charge" || clear.Limits[1].Tone != "" {
		t.Errorf("with room: %+v", clear)
	}
	// Level limits: the one that holds longer decides, and the sentence does
	// not claim it has less.
	readings[0].Left = 40.4
	if level := allowanceOf(t, allowances(readings, limitsNow, nil, nil), "codex", ""); level.Limit != "Weekly limit" || level.Why != "The weekly limit is in charge: no limit has less left." {
		t.Errorf("level limits: %+v", level)
	}
	if alone := allowanceOf(t, allowances(readings[:1], limitsNow, nil, nil), "codex", ""); alone.Why != "The 5-hour window is the only limit with a current reading." {
		t.Errorf("one limit: %q", alone.Why)
	}
	// Something left never shows as nothing left.
	readings[0].Left = 0.3
	if sliver := allowanceOf(t, allowances(readings, limitsNow, nil, nil), "codex", ""); sliver.Left != "1%" || sliver.Blocked || sliver.Limits[0].Tone != "low" {
		t.Errorf("at 0.3%%: %+v", sliver)
	}
}

func TestReadingsThatCannotBeActedOnAreShownAsSuchAndNeverColoured(t *testing.T) {
	stale := limit("antigravity", usage.Week, 3, 60*time.Hour)
	stale.Group, stale.Read = "Gemini Models", limitsNow.Add(-25*time.Minute)
	expired := limit("antigravity", usage.FiveHour, 0, -time.Minute)
	expired.Group = "Gemini Models"
	count := usage.Reading{Provider: "codex", Account: usage.LocalAccount, Key: "requests", Label: "Requests", Left: 250, Read: limitsNow}
	none := usage.Reading{Provider: "codex", Account: usage.LocalAccount, Key: "tokens", Label: "Tokens", Left: 0, Read: limitsNow}
	all := allowances([]usage.Reading{stale, expired, count, none}, limitsNow, map[string]bool{"claude": true}, nil)
	if len(all) != 3 || all[0].Provider != "claude" || all[1].Provider != "codex" || all[2].Provider != "antigravity" {
		t.Fatalf("allowances = %+v, want one for each provider in the window's order", all)
	}

	gemini := allowanceOf(t, all, "antigravity", "Gemini Models")
	if gemini.Known || gemini.Blocked || gemini.Tone != "" || gemini.Left != "" || gemini.State != "Unknown" ||
		gemini.Why != "No current reading. Relay does not act on readings that are stale, expired or not percentages." {
		t.Errorf("with only stale and expired readings: %+v", gemini)
	}
	// The expired reading said 0%. Its window is over, so that is not shown.
	if len(gemini.Limits) != 2 || row(gemini.Limits[0]) != "5-hour||expired|Expired|off" || row(gemini.Limits[1]) != "Week|3%|stale|Stale|off" {
		t.Errorf("limits = %+v", gemini.Limits)
	}
	if gemini.Read != "Last read just now" || gemini.Limits[0].Meter || gemini.Limits[0].Reset != "Passed" || gemini.Limits[1].Read != "25m ago" || gemini.Limits[1].Title != "Gemini Models · Weekly limit" {
		t.Errorf("limits = %+v", gemini.Limits)
	}

	// A session that has been quiet for a while: the reading is kept, and the
	// card says what will bring a new one.
	quiet := limit("claude", usage.Week, 4, 60*time.Hour)
	quiet.Read = limitsNow.Add(-11 * time.Minute)
	if idle := allowanceOf(t, allowances([]usage.Reading{quiet}, limitsNow, nil, nil), "claude", ""); idle.Known || idle.Tone != "" || idle.Read != "Last read 11m ago" ||
		idle.Why != "These readings are too old to act on. Claude Code reports again with its next answer." || row(idle.Limits[0]) != "Week|4%|stale|Stale|off" {
		t.Errorf("a quiet session's allowance = %+v", idle)
	}

	// A count is no percentage: 250 is not plenty and 0 does not block.
	counted := allowanceOf(t, all, "codex", "")
	if counted.Known || counted.Blocked || counted.Tone != "" {
		t.Errorf("with only counts: %+v", counted)
	}
	if len(counted.Limits) != 2 || row(counted.Limits[0]) != "Requests|250|count only|Count only|off" || row(counted.Limits[1]) != "Tokens|0|count only|Count only|off" || counted.Limits[0].Meter {
		t.Errorf("limits = %+v", counted.Limits)
	}

	// A provider nobody has read says why, in its own words.
	if claude := allowanceOf(t, all, "claude", ""); claude.Known || len(claude.Limits) != 0 || claude.Why != "Claude Code is not installed on this Mac." {
		t.Errorf("not installed: %+v", claude)
	}
	waiting := allowances(nil, limitsNow, nil, map[string]bool{"antigravity": true})
	if allowanceOf(t, waiting, "claude", "").Why != "No reading yet. Claude Code reports its limits after its first answer in a session." ||
		allowanceOf(t, waiting, "codex", "").Why != "No reading yet. Relay asks Codex when it opens and every 5 minutes." ||
		allowanceOf(t, waiting, "antigravity", "").Why != "Relay could not read Antigravity's limits. It asks again every 5 minutes." {
		t.Errorf("with nothing read: %+v", waiting)
	}
}

func TestALimitForOneModelGroupStandsApartFromTheOthers(t *testing.T) {
	grouped := func(group, key string, left float64) usage.Reading {
		r := limit("antigravity", key, left, 0)
		r.Group = group
		return r
	}
	readings := []usage.Reading{
		grouped("Gemini Models", usage.Week, 25.12), grouped("Gemini Models", usage.FiveHour, 0),
		grouped("Claude and GPT models", usage.Week, 100), grouped("Claude and GPT models", usage.FiveHour, 100),
	}
	all := allowances(readings, limitsNow, nil, nil)
	if gemini := allowanceOf(t, all, "antigravity", "Gemini Models"); !gemini.Blocked || gemini.Limit != "5-hour window" || len(gemini.Limits) != 2 || gemini.Limits[1].Role != "On hold" {
		t.Errorf("Gemini Models = %+v, want blocked by its own 5-hour window", gemini)
	}
	if other := allowanceOf(t, all, "antigravity", "Claude and GPT models"); other.Blocked || other.Left != "100%" || len(other.Limits) != 2 || other.Limits[0].Tone != "" {
		t.Errorf("Claude and GPT models = %+v, want untouched by the other group's limit", other)
	}
}

func TestTheChartShowsTheLastReadingAtEachStepAndBreaksAtAReset(t *testing.T) {
	at := func(ago time.Duration, left float64, reset time.Duration) usage.Reading {
		r := limit("claude", usage.FiveHour, left, 0)
		r.Read, r.Reset = limitsNow.Add(-ago), limitsNow.Add(reset)
		return r
	}
	// The first window ends two hours before now. The next reading comes
	// half an hour after that, in a new window.
	past := []usage.Reading{
		at(280*time.Minute, 30, -2*time.Hour),
		at(200*time.Minute, 22, -2*time.Hour),
		at(90*time.Minute, 97, 3*time.Hour),
		at(40*time.Minute, 88.6, 3*time.Hour),
	}
	current := []usage.Reading{at(2*time.Minute, 88.6, 3*time.Hour), limit("claude", usage.Week, 50, 90*time.Hour)}
	// Codex was last heard an hour ago, with a value it has had for a day.
	heard := limit("codex", usage.FiveHour, 64, 2*time.Hour)
	heard.Read = limitsNow.Add(-time.Hour)
	count := usage.Reading{Provider: "antigravity", Account: usage.LocalAccount, Key: usage.FiveHour, Label: "Requests", Left: 12, Read: limitsNow}
	current = append(current, heard, count)

	got := history(current, past, usage.FiveHour, limitsNow)
	if got.Updated != "Updated just now" || len(got.Times) != 21 || got.Times[0] != "10:30" || got.Times[4] != "11:30" || got.Times[20] != "Now" {
		t.Errorf("times = %v", got.Times)
	}
	if len(got.Lines) != 3 || got.Lines[0].Name != "Claude Code" || got.Lines[1].Name != "Codex" || got.Lines[2].Name != "Antigravity" {
		t.Fatalf("lines = %+v", got.Lines)
	}
	draw := func(line Line) string {
		var out []string
		for _, p := range line.Points {
			switch {
			case p.Left == nil:
				out = append(out, "-")
			case p.Opens:
				out = append(out, "|"+strings.TrimSuffix(percent(*p.Left), "%"))
			default:
				out = append(out, strings.TrimSuffix(percent(*p.Left), "%"))
			}
		}
		return strings.Join(out, " ")
	}
	// Nothing before the first reading, nothing between the end of the first
	// window and the next reading, and no line across that reset.
	if line := draw(got.Lines[0]); line != "- - 30 30 30 30 30 22 22 22 22 22 - - |97 97 97 97 89 89 89" {
		t.Errorf("Claude Code's line = %s", line)
	}
	// A value repeated since before the chart is carried to the last time the
	// provider was heard, and not a step further.
	if line := draw(got.Lines[1]); line != "64 64 64 64 64 64 64 64 64 64 64 64 64 64 64 64 64 - - - -" {
		t.Errorf("Codex's line = %s", line)
	}
	if line := draw(got.Lines[2]); strings.Trim(line, "- ") != "" {
		t.Errorf("a count was drawn as a percentage: %s", line)
	}

	// The week's reading was first taken 80 hours ago.
	first := limit("claude", usage.Week, 50, 90*time.Hour)
	first.Read = limitsNow.Add(-80 * time.Hour)
	week := history(current, []usage.Reading{first}, usage.Week, limitsNow)
	if len(week.Times) != 8 || week.Times[0] != "7 days ago" || week.Times[1] != "Tue" || week.Times[7] != "Today" {
		t.Errorf("the week's times = %v", week.Times)
	}
	if len(week.Lines) != 1 || draw(week.Lines[0]) != "- - - - 50 50 50 50" {
		t.Errorf("the week's lines = %+v, want nothing before the first reading", week.Lines)
	}
}

// usageBench is a backend with a database and stand-in providers, and no core.
func usageBench(t *testing.T, installed ...string) (*Backend, chan []Allowance) {
	t.Helper()
	store, err := storage.Open(context.Background(), filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	told := make(chan []Allowance, 16)
	return &Backend{
		Store: store,
		Launcher: &session.Launcher{Executable: func(name string) (string, error) {
			for _, one := range installed {
				if one == name {
					return "/stand-in/" + name, nil
				}
			}
			return "", errors.New("not installed")
		}},
		Emit: func(event string, data any) {
			if all, ok := data.([]Allowance); ok && event == UsageChanged {
				told <- all
			}
		},
	}, told
}

func TestARefreshStoresWhatEachInstalledProviderSaysAndTellsTheWindow(t *testing.T) {
	ctx := context.Background()
	b, told := usageBench(t, "codex", "agy")
	now := time.Now()
	asked := map[string]string{}
	readers := map[string]Reader{
		"codex": func(_ context.Context, executable string) ([]usage.Reading, error) {
			asked["codex"] = executable
			return []usage.Reading{{Provider: "codex", Account: usage.LocalAccount, Key: usage.FiveHour, Label: "5 hours", Left: 85, Verified: true, Read: now, Reset: now.Add(3 * time.Hour)}}, nil
		},
		"antigravity": func(_ context.Context, executable string) ([]usage.Reading, error) {
			asked["antigravity"] = executable
			return nil, errors.New("signed out")
		},
		// Claude Code is not installed here, so it must not be asked.
		"claude": func(context.Context, string) ([]usage.Reading, error) {
			t.Error("a provider that is not installed was asked for its limits")
			return nil, nil
		},
	}
	// One provider failing is reported, and the other is still stored.
	err := RefreshUsage(ctx, b, readers)
	if err == nil || !strings.Contains(err.Error(), "desktop: refresh Antigravity's limits: signed out") || strings.Contains(err.Error(), "Codex") {
		t.Errorf("refresh error = %v, want only Antigravity's failure", err)
	}
	if asked["codex"] != "/stand-in/codex" || asked["antigravity"] != "/stand-in/agy" {
		t.Errorf("asked = %v, want each reader given its own program", asked)
	}
	stored, err := b.Store.Usage(ctx)
	if err != nil || len(stored) != 1 || stored[0].Provider != "codex" || stored[0].Left != 85 {
		t.Fatalf("stored = %+v, %v; want Codex's reading", stored, err)
	}
	select {
	case all := <-told:
		if codex := allowanceOf(t, all, "codex", ""); codex.Left != "85%" || codex.Limit != "5-hour window" {
			t.Errorf("the window was told %+v about Codex", codex)
		}
		if agy := allowanceOf(t, all, "antigravity", ""); agy.Known || agy.Why != "Relay could not read Antigravity's limits. It asks again every 5 minutes." {
			t.Errorf("the window was told %+v about Antigravity", agy)
		}
		if claude := allowanceOf(t, all, "claude", ""); claude.Why != "Claude Code is not installed on this Mac." {
			t.Errorf("the window was told %+v about Claude Code", claude)
		}
	default:
		t.Fatal("the window was not told after a refresh")
	}
	// The window's own question gets the same answer.
	listed, err := (&Usage{Backend: b}).List(ctx)
	if err != nil || allowanceOf(t, listed, "codex", "").Left != "85%" {
		t.Errorf("listed = %+v, %v", listed, err)
	}

	// Once the provider answers again, the note about the failure goes.
	readers["antigravity"] = func(context.Context, string) ([]usage.Reading, error) {
		return []usage.Reading{{Provider: "antigravity", Account: usage.LocalAccount, Group: "Gemini Models", Key: usage.Week, Label: "Weekly Limit Remaining", Left: 25.1, Verified: true, Read: time.Now()}}, nil
	}
	if err := RefreshUsage(ctx, b, readers); err != nil {
		t.Fatal(err)
	}
	<-told
	listed, err = (&Usage{Backend: b}).List(ctx)
	if err != nil || allowanceOf(t, listed, "antigravity", "Gemini Models").Left != "25%" {
		t.Errorf("after Antigravity answered: %+v, %v", listed, err)
	}
	chart, err := (&Usage{Backend: b}).History(ctx, usage.Week)
	if err != nil || len(chart.Lines) != 1 || chart.Lines[0].Name != "Antigravity · Gemini Models" || chart.Lines[0].Points[7].Left == nil || *chart.Lines[0].Points[7].Left != 25 {
		t.Errorf("the week's chart = %+v, %v", chart, err)
	}
	if _, err := (&Usage{Backend: b}).History(ctx, "month"); err == nil {
		t.Error("a chart was drawn for a limit Relay does not chart")
	}
}

func TestTheWatchReadsAtOnceAndStopsWithTheApp(t *testing.T) {
	b, told := usageBench(t, "codex")
	ctx, stop := context.WithCancel(context.Background())
	readers := map[string]Reader{"codex": func(context.Context, string) ([]usage.Reading, error) {
		return nil, errors.New("not answering")
	}}
	failed := make(chan error, 4)
	stopped := make(chan struct{})
	go func() {
		WatchUsage(ctx, b, readers, func(err error) { failed <- err })
		close(stopped)
	}()
	select {
	case err := <-failed:
		if !strings.Contains(err.Error(), "not answering") {
			t.Errorf("failure = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the watch never asked the provider")
	}
	select {
	case <-told:
	case <-time.After(5 * time.Second):
		t.Fatal("the window was not told when the watch began")
	}
	stop()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the watch did not stop with its context")
	}
}

func TestAnUntouchedLimitWithNoResetTimeHasNotStarted(t *testing.T) {
	got := allowanceOf(t, allowances([]usage.Reading{limit("claude", usage.FiveHour, 100, 0)}, limitsNow, nil, nil), "claude", "")
	if len(got.Limits) != 1 || got.Limits[0].Reset != "Not started" || got.Limits[0].Note != "unused" {
		t.Errorf("an untouched limit reads %+v", got.Limits)
	}
}
