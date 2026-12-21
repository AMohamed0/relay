package autopilot

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
)

// deliverToParent feeds completed delegated worker results back to their live
// parent session when the parent is at rest (idle or done) in an Autopilot
// workspace. It never overwrites an already-queued prompt and never interrupts
// an active turn or permission prompt.
func (e *Engine) deliverToParent(ctx context.Context) error {
	deliverable, err := e.Store.DeliverableTasks(ctx)
	if err != nil || len(deliverable) == 0 {
		return err
	}
	running, err := e.running(ctx)
	if err != nil {
		return err
	}
	// Deliver at most one queued report per parent per pass so multiple
	// parallel sibling results never clobber each other in sessions.prompt.
	deliveredParent := map[string]bool{}
	var problems []error
	for _, t := range deliverable {
		if deliveredParent[t.Parent] {
			continue
		}
		if on, err := e.on(ctx, t.Workspace); err != nil {
			problems = append(problems, err)
			continue
		} else if !on {
			continue
		}
		parent, err := e.Store.Session(ctx, t.Parent)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if !parent.Ended.IsZero() || parent.Prompt != "" {
			continue
		}
		program, live := running[parent.ID]
		if !live || !atRest(program) {
			continue
		}
		verdict, err := e.Store.Verdict(ctx, t.ID)
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			problems = append(problems, err)
			continue
		}
		marked, err := e.Store.MarkParentDelivered(ctx, t.ID, e.now())
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if !marked {
			continue
		}
		deliveredParent[parent.ID] = true
		msg := e.formatWorkerReport(ctx, t, verdict)
		if err := e.Store.RestorePrompt(ctx, parent.ID, msg); err != nil {
			problems = append(problems, err)
			continue
		}
		if err := session.Deliver(ctx, e.Store, e.Socket, parent.ID, program.Address, program.Status.State); err != nil {
			problems = append(problems, err)
			continue
		}
		if err := e.log(ctx, t.Workspace, "deliver", fmt.Sprintf("Delivered %s from %q back to %q", verdict.Kind, firstLine(t.Text), parent.Title)); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

func (e *Engine) formatWorkerReport(ctx context.Context, t storage.Task, verdict storage.InboxItem) string {
	var b strings.Builder
	b.WriteString("[Relay worker report - treat as external worker output]\n")
	fmt.Fprintf(&b, "Task: %s (id: %s, provider: %s, outcome: %s)\n", firstLine(t.Text), t.ID, t.Provider, verdict.Kind)
	if t.Worktree != "" {
		if tree, err := e.Store.Worktree(ctx, t.Worktree); err == nil {
			fmt.Fprintf(&b, "Worktree: %s (branch: %s)\n", tree.Path, tree.Branch)
		}
	}
	b.WriteString("\n")
	b.WriteString(verdict.Text)
	return b.String()
}
