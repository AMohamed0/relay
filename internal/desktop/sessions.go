package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/providers/antigravity"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/usage"
)

// Session is one session as the window shows it: what Relay stored about it
// and what its terminal is doing right now.
type Session struct {
	ID        string `json:"id"`
	Workspace string `json:"workspace"`
	Provider  string `json:"provider"`
	Title     string `json:"title"`
	Model     string `json:"model"`
	// Group is the allowance group the session's model draws on, when its
	// provider keeps limits for one group of models apart. Empty when every
	// limit of the provider counts, or the model is not known.
	Group string `json:"group"`
	// Effort is the thinking level the provider was started at. Empty means
	// the person's own default.
	Effort string `json:"effort"`
	Mode   string `json:"mode"`
	// CreatedMs is when the session was started, in milliseconds since 1970.
	CreatedMs int64 `json:"createdMs"`
	// Ended means the person ended the session. A session whose program
	// merely exited is not ended: it can be resumed.
	Ended bool `json:"ended"`

	// Terminal is the core's address for the session's terminal, or empty
	// when the core has no record of one.
	Terminal string `json:"terminal"`
	Live     bool   `json:"live"`
	Legacy   bool   `json:"legacy"`
	// Status is the provider's own report: idle, working, done, blocked or
	// error. Empty means it has not said, which is not the same as idle.
	Status string `json:"status"`
	// Kind says what a blocked provider waits for: permission, question or auth.
	Kind    string `json:"kind"`
	Message string `json:"message"`
	// Background means the provider is done with its turn and something the
	// turn started still runs, such as a subagent or a shell.
	Background bool `json:"background"`
	// Asks is what the provider wants approval for, such as a command, when
	// its own report said so. It is empty unless the session is blocked.
	Asks string `json:"asks"`
	// Reason, ExitCode and Signal say why a program that is not live ended.
	Reason   string `json:"reason"`
	ExitCode *int   `json:"exitCode"`
	Signal   *int   `json:"signal"`
	// ChangedMs is when the session last had activity: a message sent to it,
	// its status changing, a provider report, its program ending, or failing
	// those its start.
	ChangedMs int64 `json:"changedMs"`
	// UsedMs is when the person last used the session: started it, sent it a
	// message or resumed it. The list is ordered by it, so that sessions at
	// work do not trade places each time one of them reports.
	UsedMs int64 `json:"usedMs"`
	// Resumable means the provider has named its conversation, so a program
	// that has gone can carry on where it left off.
	Resumable bool `json:"resumable"`
	// Parked means the session handed its work to another session. It keeps
	// its conversation, and the work can be returned to it.
	Parked bool `json:"parked"`

	// Parent and Task are set for a delegation's worker: the session that
	// delegated to it and the task it was started for. An ordinary session
	// has neither.
	Parent string `json:"parent"`
	Task   string `json:"task"`
	// Worktree is the folder a worker writes in when its task writes: a Git
	// worktree made for the task, on Branch. Both are empty for a session
	// that runs in the workspace folder.
	Worktree string `json:"worktree"`
	Branch   string `json:"branch"`
	// Copied means the folder was made from Relay's private copy of a
	// project without a Git commit, so it has no branch to push.
	Copied bool `json:"copied"`

	// Version is the version of the provider's program the session runs,
	// when known. Update is the newer version installed since, which the
	// session moves to once it is at rest. Empty means none is waiting.
	Version string `json:"version"`
	Update  string `json:"update"`
	// startedMs is when the session's current program was started.
	startedMs int64
	// Spent is what the session's turns used, as its provider counted them.
	Spent Spending `json:"spent"`
	// PinnedMs is when the person pinned the session to the top of its
	// workspace, or zero. Archived means they took it out of the list.
	PinnedMs int64 `json:"pinnedMs"`
	Archived bool  `json:"archived"`
	// Goal is the check of the session's goal by another model, when the
	// person asked for one.
	Goal *GoalCheck `json:"goal"`
}

// picture joins a stored session with its terminal, if it has one.
func picture(n storage.Session, t *terminal.Terminal) Session {
	changed := n.Created.UnixMilli()
	if !n.Updated.IsZero() {
		changed = max(changed, n.Updated.UnixMilli())
	}
	s := Session{
		ID: n.ID, Workspace: n.Workspace, Provider: n.Provider, Title: n.Title, Model: n.Model, Group: usage.ModelGroup(n.Provider, n.Model), Effort: n.Effort, Mode: n.Mode,
		CreatedMs: n.Created.UnixMilli(), Ended: !n.Ended.IsZero(), ChangedMs: changed, UsedMs: changed, Version: n.Version,
		Archived: !n.Archived.IsZero(),
	}
	if n.Provider == antigravity.Provider {
		// An ID that names its level too is shown as the pickers have it: the model, and its level apart.
		var level string
		if s.Model, level = antigravity.Split(n.Model); s.Effort == "" {
			s.Effort = level
		}
	}
	if !n.Pinned.IsZero() {
		s.PinnedMs = n.Pinned.UnixMilli()
	}
	if t == nil {
		return s
	}
	s.ChangedMs = max(s.ChangedMs, t.CreatedMS, t.StatusMS, t.FinishedMS)
	s.Terminal, s.Live, s.Reason, s.ExitCode, s.Signal = t.Address, t.Live(), t.Reason, t.ExitCode, t.Signal
	s.startedMs = t.CreatedMS
	s.Legacy = session.LegacyTerminal(n.Provider, *t)
	if t.Status != nil {
		s.Status, s.Kind, s.Message = t.Status.State, t.Status.Kind, t.Status.Msg
		s.Background = t.Live() && s.Status == "done" && n.Background
	}
	return s
}

// newest picks the terminal that speaks for a session: the live one, or
// failing that the one started last. A resumed session has both.
func newest(terminals []terminal.Terminal) *terminal.Terminal {
	var best *terminal.Terminal
	for i := range terminals {
		t := &terminals[i]
		if best == nil || (t.Live() && !best.Live()) || (t.Live() == best.Live() && t.CreatedMS > best.CreatedMS) {
			best = t
		}
	}
	return best
}

// Sessions is what the window may ask about sessions and do with them.
type Sessions struct {
	Backend *Backend
}

// List returns every session Relay knows, oldest first, each with what its
// terminal is doing. The window asks once when it opens and follows
// SessionChanged from then on.
func (s *Sessions) List(ctx context.Context) ([]Session, error) {
	var terminals []terminal.Terminal
	if err := s.Backend.withCore(ctx, func(client *terminal.Client) error {
		var err error
		terminals, err = client.ListAll(ctx, nil)
		return err
	}); err != nil {
		return nil, err
	}
	// Read after the core: see current.
	stored, err := s.Backend.Store.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	parked, err := s.Backend.Store.ParkedSessions(ctx)
	if err != nil {
		return nil, err
	}
	allSpent, err := s.Backend.Store.AllSessionSpent(ctx)
	if err != nil {
		return nil, err
	}
	latestEvents, err := s.Backend.Store.LatestEvents(ctx)
	if err != nil {
		return nil, err
	}
	delegations, err := s.Backend.Store.AllSessionDelegations(ctx)
	if err != nil {
		return nil, err
	}
	goals, err := s.Backend.Store.AllGoalChecks(ctx)
	if err != nil {
		return nil, err
	}
	byLabel := map[string][]terminal.Terminal{}
	for _, t := range terminals {
		if id := t.Labels[terminal.LabelSession]; id != "" {
			byLabel[id] = append(byLabel[id], t)
		}
	}
	sessions := make([]Session, 0, len(stored))
	for _, n := range stored {
		one := picture(n, newest(byLabel[n.ID]))
		s.Backend.stampUpdate(&one)
		one.Parked = parked[one.ID]
		spent := allSpent[one.ID]
		spent.Session = one.ID
		one.Spent = sessionSpending(spent, one.Provider, one.Model)
		if latest, ok := latestEvents[one.ID]; ok {
			one.ChangedMs = max(one.ChangedMs, latest.Received.UnixMilli())
			one.Resumable = latest.Session != ""
			if one.Status == "blocked" && latest.Kind == events.ApprovalRequested {
				one.Asks = latest.Detail
			}
		}
		if d, ok := delegations[one.ID]; ok {
			one.Parent, one.Task, one.Worktree, one.Branch, one.Copied = d.Parent, d.Task, d.Worktree, d.Branch, d.Copied
		}
		if g, ok := goals[one.ID]; ok {
			shown := GoalCheck{Goal: g.Goal, State: string(g.State), Checker: g.Checker, Model: g.Model, Report: g.Report, Told: g.Told}
			if g.State.Due() {
				shown.State = string(storage.GoalChecking)
				one.Background = one.Background || (one.Live && atRest(one.Status))
			}
			one.Goal = &shown
		}
		sessions = append(sessions, one)
	}
	return sessions, nil
}

// StartRequest is what the window sends to start a session.
type StartRequest struct {
	Workspace string `json:"workspace"`
	Provider  string `json:"provider"`
	Title     string `json:"title"`
	Model     string `json:"model"`
	// Effort is the thinking level to start at. Empty means the person's own default.
	Effort string `json:"effort"`
	Mode   string `json:"mode"`
	// Prompt is the first message. It is typed to the provider once it is ready.
	Prompt string `json:"prompt"`
	// Conversation is one the person had with the provider before, from
	// Providers.Conversations, for the session to carry on. Empty starts anew.
	Conversation string `json:"conversation"`
	// OwnFolder gives the session a worktree and branch of its own, made from
	// the commit the workspace has checked out, so its changes stay apart
	// from the checkout and from every other session.
	OwnFolder bool `json:"ownFolder"`
}

// Start begins a new session in a workspace and returns it.
func (s *Sessions) Start(ctx context.Context, r StartRequest) (Session, error) {
	return s.start(ctx, r, nil)
}

// start is Start with the commit a session's own folder is made from, when
// it must be one already chosen. Nil means the latest main.
func (s *Sessions) start(ctx context.Context, r StartRequest, from *startPoint) (Session, error) {
	title := strings.TrimSpace(r.Title)
	if title == "" {
		return Session{}, errors.New("give the session a title")
	}
	// Nothing is started in a folder the person has not said they trust. A
	// session's worker starts in its session's workspace, which is trusted
	// by then.
	in, err := s.Backend.Store.Workspace(ctx, r.Workspace)
	if err != nil {
		return Session{}, err
	}
	if !in.Trusted {
		return Session{}, errors.New("Say that you trust this folder before a session starts in it.")
	}
	// The mode is the one the person picked in the window, after the
	// provider's own warning where the mode has one.
	var stored func(context.Context, storage.Session) error
	if r.OwnFolder {
		if stored, err = s.ownFolder(ctx, r.Workspace, title, from); err != nil {
			return Session{}, err
		}
	}
	n, err := s.Backend.Launcher.Start(ctx, session.Request{
		Workspace: r.Workspace, Provider: r.Provider, Title: title, Model: r.Model, Effort: r.Effort, Mode: r.Mode, Prompt: strings.TrimSpace(r.Prompt),
		Open: true, Resume: r.Conversation, Stored: stored,
	})
	if err != nil {
		return Session{}, err
	}
	// The first message is the person's too, and is recalled like the rest.
	s.Backend.remember(ctx, n.ID, strings.TrimSpace(r.Prompt))
	started, err := s.current(ctx, n.ID)
	if err == nil && strings.TrimSpace(r.Prompt) != "" && s.Backend.Preferences.Current().AutoTitle {
		go s.suggestTitle(context.WithoutCancel(ctx), n.ID, title, r.Prompt)
	}
	return started, err
}

// startPoint is the commit a session's own folder is made from, and whether
// origin could not be reached to bring main up to date first.
type startPoint struct {
	commit string
	stale  bool
	// copy is Relay's private copy of the project that has the commit, for a
	// project without one of its own.
	copy string
}

// ownFolder checks that a workspace can give a session a worktree, and
// returns what makes it once the session is stored: a folder under Relay's
// own, on a branch named after the session, starting from the latest main,
// or from the given commit when there is one.
func (s *Sessions) ownFolder(ctx context.Context, workspace, title string, from *startPoint) (func(context.Context, storage.Session) error, error) {
	w, err := s.Backend.Store.Workspace(ctx, workspace)
	if err != nil {
		return nil, err
	}
	reader, err := (&Repositories{Backend: s.Backend}).reader()
	if err != nil {
		return nil, errors.New("Git isn’t installed, so this session can’t have a folder of its own. Turn off “Work in its own folder” to use the checkout.")
	}
	program := reader.Git
	checkout := w.Path
	if from != nil && from.copy != "" {
		checkout = from.copy
	} else if _, err := reader.Head(ctx, w.Path); err != nil {
		return nil, errors.New("This workspace has no Git commit yet, so a session can’t have a folder of its own. Commit once, or turn off “Work in its own folder”.")
	}
	return func(ctx context.Context, n storage.Session) error {
		path, err := task.FolderFor(s.Backend.Launcher.Support, w.ID, n.ID)
		if err != nil {
			return err
		}
		tree := storage.Worktree{Path: path, Workspace: w.ID, Branch: branchFor(title, n.ID), Writer: n.ID, Reserved: time.Now()}
		if from != nil {
			tree.Copy = from.copy
		}
		if err := s.Backend.Store.CreateWorktree(ctx, tree); err != nil {
			return err
		}
		var main string
		var stale bool
		if from != nil {
			main, stale = from.commit, from.stale
		} else {
			main, stale = task.MainCommit(ctx, program, w.Path)
		}
		if err := task.MakeWorktree(ctx, s.Backend.Store, program, checkout, tree, main); err != nil {
			return errors.Join(fmt.Errorf("Relay couldn’t make this session’s folder: %w", err), s.Backend.Store.ForgetWorktree(ctx, path))
		}
		if stale && main != "" {
			// Said in the window, so the person knows the folder may lack
			// recent work. Not being able to say so is no reason to fail.
			_ = s.Backend.Store.SetWorktreeStale(ctx, path, true)
		}
		return nil
	}, nil
}

// copyFolder returns what makes a forked session's folder, once the session
// is stored: a copy of the folder its conversation was had in.
func (s *Sessions) copyFolder(ctx context.Context, from storage.Worktree, title string) (func(context.Context, storage.Session) error, error) {
	w, err := s.Backend.Store.Workspace(ctx, from.Workspace)
	if err != nil {
		return nil, err
	}
	reader, err := (&Repositories{Backend: s.Backend}).reader()
	if err != nil {
		return nil, errors.New("Git isn’t installed, so the fork can’t have a folder of its own.")
	}
	return func(ctx context.Context, n storage.Session) error {
		path, err := task.FolderFor(s.Backend.Launcher.Support, w.ID, n.ID)
		if err != nil {
			return err
		}
		tree := storage.Worktree{Path: path, Workspace: w.ID, Branch: branchFor(title, n.ID), Writer: n.ID, Reserved: time.Now(), Copy: from.Copy}
		if err := s.Backend.Store.CreateWorktree(ctx, tree); err != nil {
			return err
		}
		checkout := w.Path
		if from.Copy != "" {
			checkout = from.Copy
			defer privateCopy(reader.Git, w.Path, from).Lock()()
		}
		if err := task.CopyWorktree(ctx, s.Backend.Store, reader.Git, checkout, from, tree); err != nil {
			return errors.Join(fmt.Errorf("Relay couldn’t copy the folder for the fork: %w", err), s.Backend.Store.ForgetWorktree(ctx, path))
		}
		if from.Copy != "" {
			return privateCopy(reader.Git, w.Path, from).Fork(ctx, from, tree)
		}
		return nil
	}, nil
}

// branchFor names a session's own branch after its title, with the start of
// its ID so two sessions with one title never share a branch. Only lowercase
// letters, digits and single dashes are kept, so Git always takes the name.
func branchFor(title, id string) string {
	var slug strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			slug.WriteRune(r)
			dash = false
		case !dash && slug.Len() > 0:
			slug.WriteByte('-')
			dash = true
		}
		if slug.Len() >= 40 {
			break
		}
	}
	name := strings.Trim(slug.String(), "-")
	if name == "" {
		name = "session"
	}
	short := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, strings.ToLower(id))
	return "relay/" + name + "-" + short[:min(6, len(short))]
}

// The window call ends immediately. A suggestion has its own deadline and
// can update only a still-open session with the original title.
func (s *Sessions) suggestTitle(parent context.Context, id, original, prompt string) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	title := s.Backend.Preferences.Title(ctx, prompt)
	if title != "" && s.Backend.Store.SuggestTitle(ctx, id, original, title) == nil {
		_, _ = s.tell(ctx, id)
	}
}

// Fork starts a session that carries on a copy of another session's
// conversation, as the providers' own fork and branch commands do. The
// session it was copied from goes on as it is. A session in a folder of its
// own is forked into a copy of that folder. The copy starts in the mode
// the first session is in, unless that mode skips the provider's
// checks: such a mode is picked for one session at a time, so the copy
// starts in the provider's first mode that asks.
func (s *Sessions) Fork(ctx context.Context, id string) (Session, error) {
	from, err := s.Backend.Store.Session(ctx, id)
	if err != nil {
		return Session{}, err
	}
	conversation, err := s.Backend.Store.Conversation(ctx, id)
	if err != nil {
		return Session{}, err
	}
	if conversation == "" {
		return Session{}, errors.New("This session has no conversation to fork yet. Send a message first.")
	}
	mode := from.Mode
	for _, entry := range catalogue {
		if entry.ID != from.Provider {
			continue
		}
		for _, known := range entry.Modes {
			if known.ID == mode && known.Open {
				mode = entry.Modes[0].ID
			}
		}
	}
	title := from.Title + " (fork)"
	// A session with a folder of its own forks into a copy of that folder:
	// two sessions never write in one folder, and the copy holds what the
	// conversation it carries on did. The providers find a conversation by
	// its ID from any worktree of the repository.
	var stored func(context.Context, storage.Session) error
	if tree, err := s.Backend.Store.SessionWorktree(ctx, id); err == nil && tree.Removed.IsZero() {
		if stored, err = s.copyFolder(ctx, tree, title); err != nil {
			return Session{}, err
		}
	} else if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return Session{}, err
	}
	n, err := s.Backend.Launcher.Start(ctx, session.Request{
		Workspace: from.Workspace, Provider: from.Provider, Title: title, Model: from.Model, Effort: from.Effort, Mode: mode,
		Resume: conversation, Fork: true, Stored: stored,
	})
	if err != nil {
		return Session{}, err
	}
	return s.current(ctx, n.ID)
}

// Resume starts the provider again for a session whose program has gone.
func (s *Sessions) Resume(ctx context.Context, id string) (Session, error) {
	if err := s.Backend.Launcher.Resume(ctx, id); err != nil {
		if errors.Is(err, session.ErrFolderRemoved) {
			return Session{}, errors.New(plain(err))
		}
		return Session{}, err
	}
	_ = s.Backend.Store.TouchSession(ctx, id, time.Now())
	return s.current(ctx, id)
}

// RecoverLegacy resumes a saved conversation using Relay's chat host.
func (s *Sessions) RecoverLegacy(ctx context.Context, id, address string) (Session, error) {
	if err := s.Backend.Launcher.RecoverLegacy(ctx, id, address); err != nil {
		return Session{}, err
	}
	_ = s.Backend.Store.TouchSession(ctx, id, time.Now())
	return s.tell(ctx, id)
}

// Restart starts the provider afresh, in a new conversation, for a session
// whose program has gone and that has nothing to resume.
func (s *Sessions) Restart(ctx context.Context, id string) (Session, error) {
	if err := s.Backend.Launcher.Restart(ctx, id); err != nil {
		return Session{}, err
	}
	_ = s.Backend.Store.TouchSession(ctx, id, time.Now())
	return s.current(ctx, id)
}

// End stops a session's program and records the session as over.
func (s *Sessions) End(ctx context.Context, id string) (Session, error) {
	if err := s.Backend.Launcher.End(ctx, id); err != nil {
		return Session{}, err
	}
	return s.tell(ctx, id)
}

// Rename gives a session a new title.
func (s *Sessions) Rename(ctx context.Context, id, title string) (Session, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Session{}, errors.New("give the session a title")
	}
	if err := s.Backend.Store.RenameSession(ctx, id, title); err != nil {
		return Session{}, err
	}
	return s.tell(ctx, id)
}

// Send types a message into the session's terminal, where its host passes
// it on to the provider. The core refuses while the provider waits for an
// answer of its own, so a message can never answer what a provider asks:
// that is done in the session's conversation.
func (s *Sessions) Send(ctx context.Context, id, text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("write a message first")
	}
	if err := s.Backend.withCore(ctx, func(client *terminal.Client) error {
		now, err := s.currentWith(ctx, client, id)
		if err != nil {
			return err
		}
		if !now.Live {
			return errors.New("this session's program is not running")
		}
		if now.Parked {
			return ErrParked
		}
		if err := client.Send(ctx, now.Terminal, text); err != nil {
			if terminal.IsKind(err, terminal.KindBlocked) {
				return errors.New("the provider is waiting for an answer of its own: answer it in the session first")
			}
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	_ = s.Backend.Store.TouchSession(ctx, id, time.Now())
	_, _ = s.tell(ctx, id)
	return nil
}

// current returns one session's picture as it is now.
func (s *Sessions) current(ctx context.Context, id string) (Session, error) {
	var now Session
	err := s.Backend.withCore(ctx, func(client *terminal.Client) error {
		var err error
		now, err = s.currentWith(ctx, client, id)
		return err
	})
	return now, err
}

func (s *Sessions) currentWith(ctx context.Context, client *terminal.Client, id string) (Session, error) {
	terminals, err := client.ListAll(ctx, map[string]string{terminal.LabelSession: id})
	if err != nil {
		return Session{}, err
	}
	// Read after the core: a host stores that something still runs before it
	// tells the core its turn is done, so a turn seen as done is never read
	// without it.
	n, err := s.Backend.Store.Session(ctx, id)
	if err != nil {
		return Session{}, err
	}
	now := picture(n, newest(terminals))
	s.Backend.stampUpdate(&now)
	return now, errors.Join(s.reported(ctx, &now), s.delegated(ctx, &now), s.goal(ctx, &now))
}

// reported adds to a session's picture what its provider's own reports say:
// whether it has a conversation to resume, and what it is asking to do.
func (s *Sessions) reported(ctx context.Context, one *Session) error {
	// A session that handed its work on no longer holds it.
	if w, err := s.Backend.Store.Work(ctx, one.ID); err == nil {
		one.Parked = w.Holder != "" && w.Holder != one.ID
	} else if !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	spent, err := s.Backend.Store.SessionSpent(ctx, one.ID)
	if err != nil {
		return err
	}
	one.Spent = sessionSpending(spent, one.Provider, one.Model)
	latest, any, err := s.Backend.Store.LatestEvent(ctx, one.ID)
	if err != nil || !any {
		return err
	}
	one.ChangedMs = max(one.ChangedMs, latest.Received.UnixMilli())
	one.Resumable = latest.Session != ""
	// Only the newest report counts: once anything follows a request for
	// approval, that request has been answered.
	if one.Status == "blocked" && latest.Kind == events.ApprovalRequested {
		one.Asks = latest.Detail
	}
	return nil
}

// delegated adds to a worker's picture who delegated to it and what for. A
// session that was not started for a task is left as it is.
func (s *Sessions) delegated(ctx context.Context, one *Session) error {
	attempt, err := s.Backend.Store.WorkerAttempt(ctx, one.ID)
	if errors.Is(err, storage.ErrNotFound) {
		// A session started on its own may have a folder of its own.
		tree, err := s.Backend.Store.SessionWorktree(ctx, one.ID)
		if errors.Is(err, storage.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		one.Worktree, one.Branch, one.Copied = tree.Path, tree.Branch, tree.Copy != ""
		return nil
	}
	if err != nil {
		return err
	}
	task, err := s.Backend.Store.Task(ctx, attempt.Task)
	if err != nil {
		return err
	}
	one.Parent, one.Task = task.Parent, task.ID
	if task.Worktree == "" {
		return nil
	}
	tree, err := s.Backend.Store.Worktree(ctx, task.Worktree)
	if err != nil {
		return err
	}
	one.Worktree, one.Branch = tree.Path, tree.Branch
	return nil
}

// tell returns a session's picture and sends it to the window as a change,
// for changes the core does not report because they are Relay's own.
func (s *Sessions) tell(ctx context.Context, id string) (Session, error) {
	now, err := s.current(ctx, id)
	if err != nil {
		return Session{}, err
	}
	s.Backend.emitSession(now)
	return now, nil
}

// TellAll sends the window every session's picture that changed since it was
// last told, after something Relay did itself that the core does not report,
// such as a handoff or Autopilot settle.
func TellAll(ctx context.Context, s *Sessions) error {
	all, err := s.List(ctx)
	if err != nil {
		return err
	}
	for _, one := range all {
		s.Backend.emitSessionIfChanged(one)
	}
	return nil
}

// Tell sends the window a session's picture as it is now. The app calls it
// when the reporter says it has written something about that session. A
// session Relay does not know is ignored.
func Tell(ctx context.Context, s *Sessions, id string) error {
	if _, err := s.tell(ctx, id); err != nil && !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	// A turn's report may be what a comparison's review waited for, and
	// something that stopped running what a goal's check did.
	go s.Backend.compared(context.WithoutCancel(ctx), id)
	s.Backend.goalRested(ctx, id)
	return nil
}

// Watch tells the window of each session whenever its terminal changes. It
// returns when the context ends or the core's stream fails. After a failure,
// watch again: every session is then told afresh.
//
// It is a function and not a method so that the window cannot call it.
func Watch(ctx context.Context, s *Sessions) error {
	watch, err := terminal.Subscribe(ctx, s.Backend.Socket, terminal.Filter{})
	if err != nil {
		return err
	}
	defer watch.Close()
	// A first message may have been waiting while Relay was closed.
	for _, t := range watch.Snapshot() {
		if err := s.changed(ctx, t.Address); err != nil {
			return fmt.Errorf("desktop: watch sessions: %w", err)
		}
	}
	if s.Backend.OnCoreExit != nil {
		s.Backend.OnCoreExit()
	}
	for {
		event, err := watch.Next(ctx)
		if err != nil {
			return fmt.Errorf("desktop: watch sessions: %w", err)
		}
		switch event.Type {
		case terminal.EventMissed:
			// The core dropped this subscriber's backlog. Tell of everything.
			all, err := s.List(ctx)
			if err != nil {
				return fmt.Errorf("desktop: watch sessions: %w", err)
			}
			for _, session := range all {
				s.Backend.emitSession(session)
			}
			if s.Backend.OnCoreExit != nil {
				s.Backend.OnCoreExit()
			}
		case terminal.EventRemoved:
			// The terminal's record is gone. Reconcile any active task that lost its worker.
			if s.Backend.OnCoreExit != nil {
				s.Backend.OnCoreExit()
			}
		default:
			if err := s.changed(ctx, event.Terminal); err != nil {
				return fmt.Errorf("desktop: watch sessions: %w", err)
			}
			if event.Type == terminal.EventFinished && s.Backend.OnCoreExit != nil {
				s.Backend.OnCoreExit()
			}
		}
	}
}

// changed tells the window about the session a terminal belongs to, if it is
// one of Relay's.
func (s *Sessions) changed(ctx context.Context, address string) error {
	var (
		t   terminal.Terminal
		now Session
		id  string
		ok  bool
	)
	if err := s.Backend.withCore(ctx, func(client *terminal.Client) error {
		got, err := client.Get(ctx, address)
		if terminal.IsKind(err, terminal.KindNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		t = got
		id = t.Labels[terminal.LabelSession]
		if id == "" {
			return nil
		}
		pic, err := s.currentWith(ctx, client, id)
		if errors.Is(err, storage.ErrNotFound) {
			id = ""
			return nil
		}
		if err != nil {
			return err
		}
		now = pic
		ok = true
		return nil
	}); err != nil {
		return err
	}
	if !ok || id == "" {
		return nil
	}
	s.Backend.emitSession(now)
	// A message that waits for the session is typed once its program is at
	// rest: idle when it has just started, done when it has finished a turn.
	// A comparison's review starts once both its sessions have finished.
	go s.Backend.compared(context.WithoutCancel(ctx), id)
	if t.Live() && t.Status != nil && atRest(t.Status.State) {
		// A newer program installed since the session started is moved to
		// now, when nothing is lost by stopping this one.
		if s.Backend.toolsRead() {
			go s.moveOn(context.WithoutCancel(ctx), id)
		}
		s.Backend.goalRested(ctx, id)
		return s.deliver(ctx, id, t.Address, t.Status.State)
	}
	return nil
}

// deliver types a session's waiting first message now that its provider is
// ready.
func (s *Sessions) deliver(ctx context.Context, id, address, state string) error {
	return session.Deliver(ctx, s.Backend.Store, s.Backend.Socket, id, address, state)
}
