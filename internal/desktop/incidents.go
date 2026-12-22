package desktop

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AMohamed0/relay/internal/autopilot"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
)

// IncidentItem is one deduplicated recovery or PR incident shown in Inbox.
type IncidentItem struct {
	ID                   string `json:"id"`
	Kind                 string `json:"kind"`
	Status               string `json:"status"`
	Workspace            string `json:"workspace"`
	Task                 string `json:"task"`
	Session              string `json:"session"`
	Parent               string `json:"parent"`
	Provider             string `json:"provider"`
	Title                string `json:"title"`
	Detail               string `json:"detail"`
	Checkpoint           int    `json:"checkpoint"`
	UncertainSideEffects bool   `json:"uncertainSideEffects"`
	MissingHistory       bool   `json:"missingHistory"`
	RequiresConfirm      bool   `json:"requiresConfirm"`
	PRRepo               string `json:"prRepo"`
	PRNumber             int    `json:"prNumber"`
	PRHead               string `json:"prHead"`
	PRURL                string `json:"prUrl"`
	Attempts             int    `json:"attempts"`
	Read                 bool   `json:"read"`
	CreatedMs            int64  `json:"createdMs"`
	CanResume            bool   `json:"canResume"`
	CanFix               bool   `json:"canFix"`
	CanAddressFeedback   bool   `json:"canAddressFeedback"`
	CanHandoff           bool   `json:"canHandoff"`
	CanDecideClosed      bool   `json:"canDecideClosed"`
	CanRemoveFolder      bool   `json:"canRemoveFolder"`
}

// Incidents returns stored recovery and PR incidents newest first for Inbox,
// but not one the person cleared, unless it changed since.
func (t *Tasks) Incidents(ctx context.Context) ([]IncidentItem, error) {
	list, err := t.Backend.Store.Incidents(ctx, "")
	if err != nil {
		return nil, err
	}
	out := make([]IncidentItem, 0, len(list))
	for _, inc := range list {
		if !inc.Cleared.IsZero() && inc.Status != storage.IncidentOpen && !inc.Updated.After(inc.Cleared) {
			continue
		}
		item := IncidentItem{
			ID:                   inc.ID,
			Kind:                 string(inc.Kind),
			Status:               string(inc.Status),
			Workspace:            inc.Workspace,
			Task:                 inc.Task,
			Session:              inc.Session,
			Title:                inc.Title,
			Detail:               inc.Detail,
			Checkpoint:           inc.Checkpoint,
			UncertainSideEffects: inc.UncertainSideEffects,
			PRRepo:               inc.PRRepo,
			PRNumber:             inc.PRNumber,
			PRHead:               inc.PRHead,
			PRURL:                inc.PRURL,
			Attempts:             inc.Attempts,
			Read:                 !inc.Read.IsZero(),
			CreatedMs:            inc.Created.UnixMilli(),
		}
		if inc.Task != "" {
			if tk, err := t.Backend.Store.Task(ctx, inc.Task); err == nil {
				item.Parent = tk.Parent
				item.Provider = tk.Provider
				if item.Session == "" {
					if att, err := t.Backend.Store.Attempt(ctx, tk.Attempt); err == nil {
						item.Session = att.Session
					}
				}
			}
		}
		if item.Session != "" {
			if s, err := t.Backend.Store.Session(ctx, item.Session); err == nil && item.Provider == "" {
				item.Provider = s.Provider
			}
			conv, _ := t.Backend.Store.Conversation(ctx, item.Session)
			item.MissingHistory = conv == ""
		}
		open := inc.Status == storage.IncidentOpen
		item.RequiresConfirm = inc.UncertainSideEffects || item.MissingHistory
		item.CanResume = open && inc.Kind == storage.IncidentWorkerExit && item.Session != ""
		item.CanHandoff = open && (inc.Kind == storage.IncidentWorkerExit || inc.Kind == storage.IncidentQuotaExhausted) && item.Session != ""
		owned := inc.Task != "" || inc.Session != ""
		item.CanFix = open && inc.Kind == storage.IncidentPRFailing && owned
		item.CanAddressFeedback = open && inc.Kind == storage.IncidentPRChangesRequested && owned
		item.CanDecideClosed = open && (inc.Kind == storage.IncidentPRClosed || inc.Kind == storage.IncidentFolderKept)
		if open && (inc.Kind == storage.IncidentPRClosed || inc.Kind == storage.IncidentFolderKept) {
			_, err := t.Backend.incidentFolder(ctx, inc)
			item.CanRemoveFolder = err == nil
		}
		out = append(out, item)
	}
	return out, nil
}

// ResumeIncident manually resumes a stopped/exited worker from an Inbox incident.
// Missing conversation history or uncertain external side effects require confirm=true.
func (t *Tasks) ResumeIncident(ctx context.Context, id string, confirm bool) (Session, error) {
	inc, err := t.Backend.Store.Incident(ctx, id)
	if err != nil {
		return Session{}, err
	}
	if inc.Status != storage.IncidentOpen {
		return Session{}, errors.New("This incident is already resolved.")
	}
	if inc.Session == "" {
		return Session{}, errors.New("This incident has no worker session to resume.")
	}
	conv, _ := t.Backend.Store.Conversation(ctx, inc.Session)
	missingHistory := conv == ""
	if (inc.UncertainSideEffects || missingHistory) && !confirm {
		if inc.UncertainSideEffects {
			return Session{}, errors.New("An external action may already have run before this worker exited. Confirm before resuming.")
		}
		return Session{}, errors.New("This worker has no saved conversation history. Confirm to start a fresh worker attempt from the last checkpoint.")
	}
	now := time.Now()
	if !missingHistory {
		_ = t.Backend.Store.RestorePrompt(ctx, inc.Session, "Inspect the checkout and unfinished work before continuing. Do not repeat external actions that already succeeded.")
		if err := t.Backend.Launcher.Resume(ctx, inc.Session); err != nil {
			return Session{}, errors.New(plain(err))
		}
		_ = t.Backend.Store.ResolveIncident(ctx, inc.ID, now)
		_ = t.Backend.Store.MarkIncidentRead(ctx, inc.ID, now)
		TellInbox(t.Backend)
		return (&Sessions{Backend: t.Backend}).tell(ctx, inc.Session)
	}
	if inc.Task == "" {
		return Session{}, errors.New("This session cannot be restarted as a delegated task.")
	}
	note := "\n\nThe previous worker exited without saved conversation history. Inspect the checkout and unfinished work before continuing."
	if inc.Checkpoint > 0 {
		note = fmt.Sprintf("\n\nThe previous worker exited after local checkpoint #%d without saved conversation history. Inspect the checkout and unfinished work before continuing.", inc.Checkpoint)
	}
	made, err := t.tasks().RetryWith(ctx, inc.Task, note)
	if err != nil {
		return Session{}, errors.New(plain(err))
	}
	_ = t.Backend.Store.ResolveIncident(ctx, inc.ID, now)
	_ = t.Backend.Store.MarkIncidentRead(ctx, inc.ID, now)
	TellInbox(t.Backend)
	return t.worker(ctx, made)
}

// FixPRIncident manually launches a worker to investigate and fix failing PR checks.
func (t *Tasks) FixPRIncident(ctx context.Context, id string) (Session, error) {
	return t.actOnPRIncident(ctx, id, storage.IncidentPRFailing)
}

// AddressPRFeedback manually launches a worker to address requested PR changes.
func (t *Tasks) AddressPRFeedback(ctx context.Context, id string) (Session, error) {
	return t.actOnPRIncident(ctx, id, storage.IncidentPRChangesRequested)
}

func (t *Tasks) actOnPRIncident(ctx context.Context, id string, expected storage.IncidentKind) (Session, error) {
	inc, err := t.Backend.Store.Incident(ctx, id)
	if err != nil {
		return Session{}, err
	}
	owner := incidentOwner(inc)
	if inc.Status != storage.IncidentOpen || inc.Kind != expected || owner == "" {
		return Session{}, errors.New("This pull request incident can no longer be acted on.")
	}
	linked, err := t.Backend.Store.LinkedPRFor(ctx, owner)
	if err != nil || linked.Workspace != inc.Workspace || linked.Repo != inc.PRRepo || linked.Number != inc.PRNumber || linked.HeadSHA == "" || linked.HeadSHA != inc.PRHead || linked.State != "OPEN" {
		return Session{}, errors.New("The linked pull request changed. Refresh before continuing.")
	}
	if m := t.Backend.PullMonitor; m != nil && !m.Actionable(ctx, inc) {
		return Session{}, errors.New("Cannot verify that this pull request still needs work. Refresh and try again.")
	}
	note := autopilot.FormatUntrustedPRNote(inc.Kind, inc.PRRepo, inc.PRNumber, inc.PRHead, inc.Detail)
	if inc.Task == "" {
		writer, err := autopilot.TellFolderWriter(ctx, t.Backend.Store, t.Backend.Launcher, inc.Session, note)
		if errors.Is(err, session.ErrBusy) {
			return Session{}, errors.New("The session is busy. Try again once it finishes its turn.")
		}
		if errors.Is(err, autopilot.ErrEnded) {
			return Session{}, errors.New("This session was ended, so it can't take this on. Start a new session to work on the pull request.")
		}
		if err != nil {
			return Session{}, errors.New(plain(err))
		}
		now := time.Now()
		_ = t.Backend.Store.ResolveIncident(ctx, inc.ID, now)
		_ = t.Backend.Store.MarkIncidentRead(ctx, inc.ID, now)
		TellInbox(t.Backend)
		return (&Sessions{Backend: t.Backend}).tell(ctx, writer)
	}
	made, err := t.tasks().RetryWith(ctx, inc.Task, note)
	if err != nil {
		return Session{}, errors.New(plain(err))
	}
	now := time.Now()
	_ = t.Backend.Store.ResolveIncident(ctx, inc.ID, now)
	_ = t.Backend.Store.MarkIncidentRead(ctx, inc.ID, now)
	TellInbox(t.Backend)
	return t.worker(ctx, made)
}

// MarkIncidentRead marks one incident as read.
func (t *Tasks) MarkIncidentRead(ctx context.Context, id string) error {
	if err := t.Backend.Store.MarkIncidentRead(ctx, id, time.Now()); err != nil {
		return err
	}
	TellInbox(t.Backend)
	return nil
}

// ResolveIncident marks an incident resolved (e.g. after deciding on a closed PR).
func (t *Tasks) ResolveIncident(ctx context.Context, id string) error {
	now := time.Now()
	if err := t.Backend.Store.ResolveIncident(ctx, id, now); err != nil {
		return err
	}
	_ = t.Backend.Store.MarkIncidentRead(ctx, id, now)
	TellInbox(t.Backend)
	return nil
}
