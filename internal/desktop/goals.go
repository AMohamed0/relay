package desktop

import (
	"context"
	"errors"

	"github.com/AMohamed0/relay/internal/storage"
)

// GoalCheck is the check of a session's goal by another model, as the
// window shows it.
type GoalCheck struct {
	// Goal is what the person wrote.
	Goal string `json:"goal"`
	// State is open while the session works towards the goal, checking from
	// when it says the goal is met, and then met, missing or unchecked.
	State string `json:"state"`
	// Checker is the session that checks, once started, and Model its
	// model's name.
	Checker string `json:"checker"`
	Model   string `json:"model"`
	// Report is what the checker said or, for unchecked, why there is nothing.
	Report string `json:"report"`
	// Told means the session was sent the report, to put right what is missing.
	Told bool `json:"told"`
}

// goal adds to a session's picture the check of its goal. A session whose
// goal is still to be checked is not done.
func (s *Sessions) goal(ctx context.Context, one *Session) error {
	g, err := s.Backend.Store.GoalCheck(ctx, one.ID)
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	shown := GoalCheck{Goal: g.Goal, State: string(g.State), Model: g.Model, Report: g.Report, Told: g.Told}
	if g.State.Due() {
		shown.State = string(storage.GoalChecking)
		one.Background = one.Background || (one.Live && atRest(one.Status))
	}
	if g.Task != "" {
		check, err := s.Backend.Store.Task(ctx, g.Task)
		if err != nil {
			return err
		}
		attempt, err := s.Backend.Store.Attempt(ctx, check.Attempt)
		if err != nil {
			return err
		}
		shown.Checker = attempt.Session
	}
	one.Goal = &shown
	return nil
}

// DropGoalCheck is the person saying that a goal needs no check after all,
// or that they have seen its outcome. A check that already runs is let finish.
func (s *Sessions) DropGoalCheck(ctx context.Context, session string) (Session, error) {
	g, err := s.Backend.Store.GoalCheck(ctx, session)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return Session{}, err
	}
	if err == nil && g.State.Due() {
		return Session{}, errors.New("The check has started. End its session to stop it.")
	}
	if err := s.Backend.Store.ForgetGoal(ctx, session); err != nil {
		return Session{}, err
	}
	return s.tell(ctx, session)
}

// goalRested lets a finished goal's check start once its session has come
// to rest.
func (b *Backend) goalRested(ctx context.Context, session string) {
	if b.Read == nil {
		return
	}
	if g, err := b.Store.GoalCheck(ctx, session); err == nil && g.State == storage.GoalReached {
		b.Read()
	}
}

// commitOf is the commit a session's folder is at, or empty when Git cannot say.
func (b *Backend) commitOf(ctx context.Context, id string) string {
	reader, err := (&Repositories{Backend: b}).reader()
	if err != nil {
		return ""
	}
	n, err := b.Store.Session(ctx, id)
	if err != nil {
		return ""
	}
	dir := ""
	if tree, err := b.Store.SessionWorktree(ctx, id); err == nil && tree.Removed.IsZero() {
		dir = tree.Path
	} else if w, err := b.Store.Workspace(ctx, n.Workspace); err == nil {
		dir = w.Path
	}
	head, err := reader.Head(ctx, dir)
	if err != nil {
		return ""
	}
	return head
}
