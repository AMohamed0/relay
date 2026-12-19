package task

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/usage"
)

// ReconcileExits confirms worker terminal state through Core and records one
// deduplicated Inbox incident for any running worker that exited unexpectedly.
// Disconnects from Core, deliberate user stops, active approvals and normal
// completions never create false alarms.
func (t *Tasks) ReconcileExits(ctx context.Context) (int, error) {
	if t.Launcher == nil || t.Launcher.Socket == "" {
		return 0, nil
	}
	client, err := terminal.Dial(ctx, t.Launcher.Socket)
	if err != nil {
		// Losing contact with Core is not a worker exit.
		return 0, err
	}
	defer client.Close()
	all, err := client.ListAll(ctx, nil)
	if err != nil {
		return 0, err
	}
	bySession := map[string]*terminal.Terminal{}
	for i := range all {
		term := &all[i]
		sid := term.Labels[terminal.LabelSession]
		if sid == "" {
			continue
		}
		prev := bySession[sid]
		if prev == nil || (term.Live() && !prev.Live()) || (term.Live() == prev.Live() && term.CreatedMS > prev.CreatedMS) {
			bySession[sid] = term
		}
	}

	active, err := t.Store.ActiveTasks(ctx)
	if err != nil {
		return 0, err
	}
	readings, _ := t.Store.Usage(ctx)
	standings := usage.Standings(readings, time.Now())

	created := 0
	for _, item := range active {
		if item.State != storage.TaskRunning {
			continue
		}
		unlock := lockTask(t.Store, item.ID)
		made, recErr := t.reconcileTaskExit(ctx, item.ID, bySession, standings)
		unlock()
		if recErr != nil {
			return created, recErr
		}
		if made {
			created++
		}
	}
	return created, nil
}

func (t *Tasks) saveLocalCheckpoint(ctx context.Context, current storage.Task, sessionID, pending string) (storage.Checkpoint, error) {
	if t.Checkpoint != nil {
		return t.Checkpoint(ctx, sessionID, pending)
	}
	conversation, _ := t.Store.Conversation(ctx, sessionID)
	recent, _ := t.Store.RecentSessionEvents(ctx, sessionID, 25)
	inferredPending, uncertain := storage.InspectSideEffects(recent)
	if strings.TrimSpace(pending) == "" {
		pending = inferredPending
	}
	branch := ""
	if current.Worktree != "" {
		if tree, err := t.Store.Worktree(ctx, current.Worktree); err == nil {
			branch = tree.Branch
		}
	}
	earlier, _ := t.Store.Checkpoints(ctx, current.ID, 0)
	if len(earlier) > 0 {
		latest := earlier[len(earlier)-1]
		if latest.Session == sessionID &&
			latest.Branch == branch &&
			latest.Conversation == conversation &&
			latest.PendingAction == pending &&
			latest.UncertainSideEffects == uncertain {
			return latest, nil
		}
	}
	return t.Store.SaveCheckpoint(ctx, storage.Checkpoint{
		Session:              sessionID,
		Assembled:            true,
		Objective:            current.Text,
		Branch:               branch,
		Decisions:            "Recorded from local Relay metadata without calling a model.",
		Tests:                "Not known.",
		Next:                 "Inspect the checkout and unfinished work before continuing.",
		Conversation:         conversation,
		PendingAction:        pending,
		UncertainSideEffects: uncertain,
		Created:              time.Now(),
	})
}

func (t *Tasks) reconcileTaskExit(
	ctx context.Context,
	taskID string,
	bySession map[string]*terminal.Terminal,
	standings []usage.Standing,
) (bool, error) {
	current, err := t.Store.Task(ctx, taskID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	// Normal completion, awaiting input, queued or already failed tasks need no exit incident.
	if current.State != storage.TaskRunning {
		return false, nil
	}
	attempt, err := t.Store.Attempt(ctx, current.Attempt)
	if err != nil || attempt.State != storage.AttemptRunning {
		return false, err
	}
	worker, err := t.Store.Session(ctx, attempt.Session)
	if err != nil {
		return false, err
	}
	// Deliberate user stop (End session) is never an unexpected exit incident.
	if !worker.Ended.IsZero() {
		return false, nil
	}
	term := bySession[worker.ID]
	if term != nil && term.Live() {
		// Still running (including blocked on approval) -> keep local checkpoint fresh.
		pending := ""
		if term.Status != nil && term.Status.State == "blocked" {
			pending = term.Status.Msg
		}
		_, _ = t.saveLocalCheckpoint(ctx, current, worker.ID, pending)
		return false, nil
	}

	// Process is confirmed gone while task is still running without a report.
	// Save a local-metadata checkpoint (no AI call) before recording the incident.
	cp, cpErr := t.saveLocalCheckpoint(ctx, current, worker.ID, "")
	checkpointNum := 0
	uncertain := false
	if cpErr == nil {
		checkpointNum = cp.Number
		uncertain = cp.UncertainSideEffects
	} else {
		recent, _ := t.Store.RecentSessionEvents(ctx, worker.ID, 25)
		_, uncertain = storage.InspectSideEffects(recent)
	}

	var exitMarker, detail string
	if term != nil {
		exitMarker = term.Address + ":" + strconv.FormatInt(term.FinishedMS, 10)
		detail = describeExit(worker.Title, term, checkpointNum, uncertain)
	} else {
		exitMarker = "missing"
		detail = fmt.Sprintf("Worker for %q is no longer running in Core.", firstLine(current.Text))
		if checkpointNum > 0 {
			detail += fmt.Sprintf(" Saved checkpoint #%d.", checkpointNum)
		}
		if uncertain {
			detail += " External side effects may have already run; review before resuming."
		}
	}
	// Key per (task, attempt) so a crash loop across resumed terminals updates
	// the same incident and preserves persisted attempt/backoff counters instead
	// of resetting limits or duplicating Inbox cards.
	key := "exit:" + current.ID + ":" + attempt.ID

	kind := storage.IncidentWorkerExit
	title := firstLine(current.Text) + " · Worker exited"
	if quotaExhausted(worker, standings) {
		kind = storage.IncidentQuotaExhausted
		title = firstLine(current.Text) + " · Quota exhausted"
		detail = fmt.Sprintf("%s ran out of allowance while working on %q. Hand off to another provider or wait for reset.", worker.Provider, firstLine(current.Text))
	}

	existing, inserted, err := t.Store.RecordIncident(ctx, storage.Incident{
		Key:                  key,
		Workspace:            current.Workspace,
		Task:                 current.ID,
		Session:              worker.ID,
		Kind:                 kind,
		Status:               storage.IncidentOpen,
		Title:                title,
		Detail:               detail,
		Checkpoint:           checkpointNum,
		UncertainSideEffects: uncertain,
		LastError:            exitMarker,
		Created:              time.Now(),
	})
	if err != nil {
		return false, err
	}
	if !inserted && existing.LastError != exitMarker && existing.Status != storage.IncidentDismissed {
		// The same worker attempt exited again after a resume; reopen if needed
		// while preserving persisted attempt count, handoff flag and backoff.
		_ = t.Store.UpdateIncidentRecovery(ctx, existing.ID, existing.Attempts, existing.HandoffTried, existing.NextRetry, exitMarker, storage.IncidentOpen, time.Now())
	}
	return inserted, nil
}

// CheckpointActiveTasks persists local-metadata checkpoints for all running
// workers without making any model calls.
func (t *Tasks) CheckpointActiveTasks(ctx context.Context) error {
	if t.Launcher == nil {
		return nil
	}
	active, err := t.Store.ActiveTasks(ctx)
	if err != nil {
		return err
	}
	for _, item := range active {
		if item.State != storage.TaskRunning {
			continue
		}
		attempt, err := t.Store.Attempt(ctx, item.Attempt)
		if err != nil || attempt.State != storage.AttemptRunning {
			continue
		}
		_, _ = t.saveLocalCheckpoint(ctx, item, attempt.Session, "")
	}
	return nil
}

func describeExit(title string, term *terminal.Terminal, checkpoint int, uncertain bool) string {
	var why string
	switch {
	case term.Signal != nil:
		why = fmt.Sprintf("stopped by signal %d", *term.Signal)
	case term.ExitCode != nil && *term.ExitCode != 0:
		why = fmt.Sprintf("exited with code %d", *term.ExitCode)
	case term.Reason != "":
		why = term.Reason
	default:
		why = "exited unexpectedly"
	}
	msg := fmt.Sprintf("Worker %q %s before reporting a result.", title, why)
	if checkpoint > 0 {
		msg += fmt.Sprintf(" Last checkpoint #%d saved locally.", checkpoint)
	}
	if uncertain {
		msg += " An external action (such as push or deploy) may already have run; confirm before repeating."
	}
	return msg
}

func quotaExhausted(worker storage.Session, standings []usage.Standing) bool {
	for _, st := range standings {
		if st.Provider == worker.Provider && (st.Group == "" || st.Group == usage.ModelGroup(worker.Provider, worker.Model)) && (st.State == usage.Exhausted || (st.Limit != nil && st.Limit.Left <= 0)) {
			return true
		}
	}
	return false
}
