package storage

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
)

func seedBenchStore(b *testing.B, sessions, eventsPerSession int) (*Store, []Session) {
	b.Helper()
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })
	now := time.Now().Add(-time.Hour)
	ws := Workspace{ID: "ws-bench", Name: "bench", Path: "/tmp/bench-repo", Created: now}
	if err := store.CreateWorkspace(ctx, ws); err != nil {
		b.Fatal(err)
	}
	list := make([]Session, 0, sessions)
	for i := range sessions {
		s := Session{
			ID:        fmt.Sprintf("sess-%04d", i),
			Workspace: ws.ID,
			Provider:  "claude",
			Title:     fmt.Sprintf("Session %d", i),
			Model:     "claude-opus-5-5",
			Mode:      "acceptEdits",
			Created:   now.Add(time.Duration(i) * time.Second),
		}
		if err := store.CreateSession(ctx, s); err != nil {
			b.Fatal(err)
		}
		list = append(list, s)
		for j := range eventsPerSession {
			ev := events.Event{
				Kind:     events.ToolFinished,
				Provider: "claude",
				Session:  "conv-" + s.ID,
				Turn:     fmt.Sprintf("t-%d", j),
				Digest:   fmt.Sprintf("d-%d-%d", i, j),
			}
			if j%5 == 0 {
				ev.Kind = events.TurnEnded
				ev.Result = fmt.Sprintf("Completed turn %d for session %d with summary.", j, i)
				ev.InputTokens = 12000
				ev.OutputTokens = 450
				ev.CostUSD = 0.045
			}
			if _, err := store.Record(ctx, s.ID, ev, now.Add(time.Duration(i*100+j)*time.Millisecond)); err != nil {
				b.Fatal(err)
			}
		}
	}
	return store, list
}

func BenchmarkSessionEnrichmentLoop(b *testing.B) {
	store, sessions := seedBenchStore(b, 80, 25)
	ctx := context.Background()
	b.ResetTimer()
	for range b.N {
		for _, s := range sessions {
			if _, err := store.Work(ctx, s.ID); err != nil {
				b.Fatal(err)
			}
			if _, err := store.SessionSpent(ctx, s.ID); err != nil {
				b.Fatal(err)
			}
			if _, _, err := store.LatestEvent(ctx, s.ID); err != nil {
				b.Fatal(err)
			}
			_, _ = store.WorkerAttempt(ctx, s.ID)
			_, _ = store.SessionWorktree(ctx, s.ID)
			_, _ = store.GoalCheck(ctx, s.ID)
		}
	}
}

func BenchmarkRecapsLoop(b *testing.B) {
	store, sessions := seedBenchStore(b, 80, 25)
	ctx := context.Background()
	b.ResetTimer()
	for range b.N {
		for _, s := range sessions {
			if _, _, err := store.LastResult(ctx, s.ID); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkSessionEnrichmentBulk(b *testing.B) {
	store, _ := seedBenchStore(b, 80, 25)
	ctx := context.Background()
	b.ResetTimer()
	for range b.N {
		if _, err := store.ParkedSessions(ctx); err != nil {
			b.Fatal(err)
		}
		if _, err := store.AllSessionSpent(ctx); err != nil {
			b.Fatal(err)
		}
		if _, err := store.LatestEvents(ctx); err != nil {
			b.Fatal(err)
		}
		if _, err := store.AllSessionDelegations(ctx); err != nil {
			b.Fatal(err)
		}
		if _, err := store.AllGoalChecks(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRecapsBulk(b *testing.B) {
	store, _ := seedBenchStore(b, 80, 25)
	ctx := context.Background()
	b.ResetTimer()
	for range b.N {
		if _, err := store.ActiveLastResults(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSpentSince(b *testing.B) {
	store, _ := seedBenchStore(b, 80, 25)
	ctx := context.Background()
	since := time.Now().Add(-2 * time.Hour)
	b.ResetTimer()
	for range b.N {
		if _, err := store.SpentSince(ctx, since); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRecordEvent(b *testing.B) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(b.TempDir(), "write.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()
	now := time.Now()
	_ = store.CreateWorkspace(ctx, Workspace{ID: "w1", Name: "w1", Path: "/tmp/w1", Created: now})
	_ = store.CreateSession(ctx, Session{ID: "s1", Workspace: "w1", Provider: "claude", Title: "s1", Mode: "manual", Created: now})
	b.ResetTimer()
	for i := range b.N {
		ev := events.Event{
			Kind:     events.ToolFinished,
			Provider: "claude",
			Session:  "conv-1",
			Turn:     fmt.Sprintf("turn-%d", i),
			Digest:   fmt.Sprintf("dig-%d", i),
		}
		if _, err := store.Record(ctx, "s1", ev, now.Add(time.Duration(i)*time.Millisecond)); err != nil {
			b.Fatal(err)
		}
	}
}
