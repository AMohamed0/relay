package autopilot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
	"github.com/AMohamed0/relay/internal/usage"
)

// ErrOff means the workspace asks before each delegation: the person names
// the provider themselves, or switches Autopilot on.
var ErrOff = errors.New("autopilot: Autopilot is off for this workspace")

// Router gives work to the model the routing names, in workspaces where
// Autopilot is on, and writes down each step it takes.
type Router struct {
	Store *storage.Store
	Tasks *task.Tasks
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
}

// Work that a session may hand to a delegation by naming its kind. Planning
// is the main session's own job.
var delegable = map[Role]bool{Feature: true, Quick: true, Hard: true, Review: true}

// Delegate hands a piece of work from a session to the first model with room
// on the list for its kind, as one delegation. author names the model whose
// change a review is of, so that the review goes to another.
func (r *Router) Delegate(ctx context.Context, parent string, role Role, text, title, author string) (storage.Task, Model, error) {
	return r.delegate(ctx, order{parent: parent, role: role, text: text, title: title, author: author})
}

// order is one piece of work for the routing to place.
type order struct {
	// parent is the session the work is delegated from.
	parent string
	role   Role
	text   string
	title  string
	// author is the model that wrote the change a review is of.
	author string
	// movedUp is true for work that has moved up to the Hard list already.
	movedUp bool
	// reviews is the task whose result this work checks, when Autopilot
	// starts the review itself.
	reviews string
}

// delegate places one piece of work, and remembers how it was routed.
func (r *Router) delegate(ctx context.Context, o order) (storage.Task, Model, error) {
	parent, role, text, title := o.parent, o.role, o.text, o.title
	if !delegable[role] {
		return storage.Task{}, Model{}, fmt.Errorf("%w: %q work cannot be delegated", ErrUnlisted, role)
	}
	if role == Review {
		// A review answers with a command of its own when it finds something.
		text = strings.TrimSpace(text) + task.ReviewNote(r.Tasks.Launcher.Reporter)
	}
	session, err := r.Store.Session(ctx, parent)
	if err != nil {
		return storage.Task{}, Model{}, err
	}
	workspace, err := r.Store.Workspace(ctx, session.Workspace)
	if err != nil {
		return storage.Task{}, Model{}, err
	}
	if !workspace.Autopilot {
		return storage.Task{}, Model{}, fmt.Errorf("%w: %s", ErrOff, workspace.Name)
	}
	now := time.Now()
	if r.Now != nil {
		now = r.Now()
	}
	readings, err := r.Store.Usage(ctx)
	if err != nil {
		return storage.Task{}, Model{}, err
	}
	model, err := PickAmong(role, usage.Standings(readings, now), o.author, r.Tasks.Launcher.Installed)
	if err != nil {
		return storage.Task{}, Model{}, err
	}
	// A review reads. Everything else changes files, in a worktree of its own.
	made, err := r.Tasks.Delegate(ctx, task.Request{
		Parent: parent, Provider: model.Provider, Model: model.ID, Text: text, Title: title, Writes: role != Review,
		// Quick work runs at medium thinking and never low. Other work keeps the provider's default.
		Effort: Effort(role, ""),
	})
	if err != nil {
		return storage.Task{}, Model{}, err
	}
	name := strings.TrimSpace(title)
	if name == "" {
		name, _, _ = strings.Cut(strings.TrimSpace(text), "\n")
	}
	// Remembered so that its outcome can move the work to the right list or start its review.
	if err := r.Store.RouteWork(ctx, storage.RoutedWork{Task: made.ID, Role: string(role), Model: model.Name, MovedUp: o.movedUp, Reviews: o.reviews}); err != nil {
		return made, model, err
	}
	went := fmt.Sprintf("%q went to %s", name, model.Name)
	if role == Feature {
		// One feature goes to one model, and the log says so.
		went += ", alone"
	}
	// The delegation stands whether or not the log could be written.
	if err := r.Store.LogStep(ctx, storage.Step{Workspace: workspace.ID, Kind: string(role), Text: went, At: now}); err != nil {
		return made, model, fmt.Errorf("autopilot: the task was delegated, but the step was not logged: %w", err)
	}
	return made, model, nil
}
