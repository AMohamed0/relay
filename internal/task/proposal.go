package task

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/storage"
)

// Propose stores a delegation a session asked for, to wait for the person's
// yes. It is what a workspace that asks first does in place of Delegate.
// Nothing is started and no worktree is made.
func (t *Tasks) Propose(ctx context.Context, r Request) (storage.Proposal, error) {
	text := strings.TrimSpace(r.Text)
	if text == "" {
		return storage.Proposal{}, fmt.Errorf("task: propose: %w", ErrNoText)
	}
	parent, err := t.Store.Session(ctx, r.Parent)
	if err != nil {
		return storage.Proposal{}, err
	}
	if _, err := t.Store.WorkerAttempt(ctx, parent.ID); err == nil {
		return storage.Proposal{}, fmt.Errorf("session %s: %w", parent.ID, ErrNested)
	} else if !errors.Is(err, storage.ErrNotFound) {
		return storage.Proposal{}, err
	}
	if _, known := modes[r.Provider]; !known {
		return storage.Proposal{}, fmt.Errorf("task: propose: no provider named %q", r.Provider)
	}
	// What the person is asked to approve is what would start: a request
	// that says it only reads cannot carry a mode that edits.
	if _, err := r.mode(); err != nil {
		return storage.Proposal{}, fmt.Errorf("task: propose: %w", err)
	}
	title := strings.TrimSpace(r.Title)
	if title == "" {
		title = firstLine(text)
	}
	return t.Store.Propose(ctx, storage.Proposal{
		Parent: parent.ID, Provider: r.Provider, Model: r.Model, Mode: r.Mode, Title: title, Text: text, Criteria: strings.TrimSpace(r.Criteria), Writes: r.Writes,
		Created: time.UnixMilli(time.Now().UnixMilli()),
	})
}

// Approve is the person's yes to a proposal: the delegation starts as asked.
// If its worker cannot be started the proposal waits again, so the reason
// can be put right and the yes given once more.
func (t *Tasks) Approve(ctx context.Context, id int64) (storage.Task, error) {
	p, err := t.Store.Decide(ctx, id, storage.Approved, time.Now())
	if err != nil {
		return storage.Task{}, err
	}
	made, err := t.Delegate(ctx, Request{
		Parent: p.Parent, Provider: p.Provider, Model: p.Model, Mode: p.Mode, Title: p.Title, Text: p.Text, Criteria: p.Criteria, Writes: p.Writes,
	})
	if err != nil {
		return storage.Task{}, errors.Join(err, t.Store.Reopen(ctx, id))
	}
	return made, nil
}

// Decline is the person's no to a proposal. Nothing starts.
func (t *Tasks) Decline(ctx context.Context, id int64) error {
	_, err := t.Store.Decide(ctx, id, storage.Declined, time.Now())
	return err
}
