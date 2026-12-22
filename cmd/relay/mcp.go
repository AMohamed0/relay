package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/autopilot"
	"github.com/AMohamed0/relay/internal/mcpserver"
	"github.com/AMohamed0/relay/internal/notify"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
)

// serveMCP runs Relay's session-scoped stdio MCP server. It reads the session
// identity and sockets from RELAY_* environment variables set when Relay
// started the provider session.
func serveMCP(ctx context.Context, in io.Reader, out io.Writer) error {
	parent := os.Getenv("RELAY_SESSION")
	workerTask := os.Getenv("RELAY_TASK")
	workerAttempt := os.Getenv("RELAY_ATTEMPT")
	isWorker := workerTask != "" && workerAttempt != ""

	path := os.Getenv("PATH")
	var installed []string
	for _, p := range []struct{ name, bin string }{
		{"claude", "claude"}, {"codex", "codex"}, {"antigravity", "agy"},
	} {
		if _, err := session.Find(path, p.bin); err == nil {
			installed = append(installed, p.name)
		}
	}

	server := &mcpserver.Server{
		IsWorker:  isWorker,
		Installed: installed,
		Backend: &cliMCPBackend{
			sessionID: parent,
			socket:    os.Getenv("RELAY_SOCKET"),
			taskID:    workerTask,
			attemptID: workerAttempt,
		},
	}
	return server.Serve(ctx, in, out)
}

type cliMCPBackend struct {
	sessionID string
	socket    string
	taskID    string
	attemptID string
}

func (b *cliMCPBackend) openTasks(ctx context.Context) (*storage.Store, *task.Tasks, error) {
	database, err := storage.DefaultPath()
	if err != nil {
		return nil, nil, err
	}
	reporter, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	if reporter, err = filepath.EvalSymlinks(reporter); err != nil {
		return nil, nil, err
	}
	store, err := storage.Open(ctx, database)
	if err != nil {
		return nil, nil, err
	}
	path := os.Getenv("PATH")
	tasks := &task.Tasks{Store: store, Launcher: &session.Launcher{
		Store: store, Socket: b.socket, Reporter: reporter, Database: database, Support: filepath.Dir(database),
		Notify:     os.Getenv("RELAY_NOTIFY"),
		App:        os.Getenv("RELAY_APP"),
		ChatsDir:   os.Getenv("RELAY_CHATS"),
		Env:        map[string]string{"PATH": path},
		Executable: func(name string) (string, error) { return session.Find(path, name) },
	}}
	return store, tasks, nil
}

func (b *cliMCPBackend) Delegate(ctx context.Context, args mcpserver.DelegateArgs) (string, error) {
	if b.sessionID == "" || b.socket == "" {
		return "", errors.New("delegate from inside a session Relay started: RELAY_SESSION and RELAY_SOCKET are not set")
	}
	role := strings.TrimSpace(args.Role)
	provider := strings.TrimSpace(args.Provider)
	text := strings.TrimSpace(args.Task)
	if text == "" {
		return "", errors.New("task text is required")
	}
	if (role == "") == (provider == "") {
		return "", errors.New("provide either role (feature|quick|hard|review|security) or provider (claude|codex|antigravity), not both")
	}
	store, tasks, err := b.openTasks(ctx)
	if err != nil {
		return "", err
	}
	defer store.Close()

	if role != "" {
		author := ""
		if autopilot.Role(role) == autopilot.Review || autopilot.Role(role) == autopilot.Security {
			if s, err := store.Session(ctx, b.sessionID); err == nil {
				author = autopilot.ModelName(s)
			}
		}
		router := &autopilot.Router{Store: store, Tasks: tasks}
		made, chosen, err := router.DelegateWith(ctx, autopilot.Delegation{
			Parent: b.sessionID, Role: autopilot.Role(role), Text: text, Criteria: args.Criteria, Title: args.Title, Author: author,
		})
		notify.Send(os.Getenv("RELAY_NOTIFY"), notify.Inbox)
		if errors.Is(err, autopilot.ErrOff) {
			return "", errors.New("autopilot is off for this workspace: name a provider explicitly or ask the user to enable Autopilot")
		}
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Delegated %s task %s to %s (%s). Results will arrive automatically when ready.", role, made.ID, chosen.Name, chosen.Provider), nil
	}

	req := task.Request{
		Parent: b.sessionID, Provider: provider, Text: text, Criteria: args.Criteria,
		Writes: args.Write, Model: args.Model, Title: args.Title,
	}
	asks, err := asksFirst(ctx, store, b.sessionID)
	if err != nil {
		return "", err
	}
	if asks {
		if _, err := tasks.Propose(ctx, req); err != nil {
			return "", err
		}
		notify.Send(os.Getenv("RELAY_NOTIFY"), notify.Inbox)
		return "Proposed delegation in Relay Inbox for user approval.", nil
	}
	made, err := tasks.Delegate(ctx, req)
	notify.Send(os.Getenv("RELAY_NOTIFY"), notify.Inbox)
	if err != nil {
		return "", err
	}
	name, _, _ := strings.Cut(made.Text, "\n")
	if strings.TrimSpace(args.Title) != "" {
		name = strings.TrimSpace(args.Title)
	}
	_ = store.LogStep(ctx, storage.Step{
		Workspace: made.Workspace, Kind: "delegation",
		Text: fmt.Sprintf("%q went to %s, as its session asked", name, made.Provider),
		At:   time.Now(),
	})
	return fmt.Sprintf("Delegated task %s to %s. Results will arrive automatically when ready.", made.ID, made.Provider), nil
}

func (b *cliMCPBackend) BeforePush(ctx context.Context) (string, error) {
	if b.sessionID == "" || b.socket == "" {
		return "", errors.New("ask from inside a session Relay started: RELAY_SESSION and RELAY_SOCKET are not set")
	}
	store, tasks, err := b.openTasks(ctx)
	if err != nil {
		return "", err
	}
	defer store.Close()
	engine := &autopilot.Engine{Store: store, Router: &autopilot.Router{Store: store, Tasks: tasks}, Socket: b.socket}
	out, err := engine.BeforePush(ctx, b.sessionID)
	notify.Send(os.Getenv("RELAY_NOTIFY"), notify.Inbox)
	return out, err
}

func (b *cliMCPBackend) Inbox(ctx context.Context, args mcpserver.InboxArgs) (string, error) {
	database, err := storage.DefaultPath()
	if err != nil {
		return "", err
	}
	store, err := storage.Open(ctx, database)
	if err != nil {
		return "", err
	}
	defer store.Close()
	tasks := &task.Tasks{Store: store}
	reports, err := tasks.Inbox(ctx, b.sessionID)
	if err != nil {
		return "", err
	}
	if len(reports) == 0 {
		return "No reports in the inbox.", nil
	}
	var out strings.Builder
	for _, r := range reports {
		state := "unread"
		if !r.Read.IsZero() {
			state = "read"
		}
		fmt.Fprintf(&out, "[#%d %s %s task=%s]\n%s\n\n", r.ID, r.Kind, state, r.Task, r.Text)
		if args.MarkRead && r.Read.IsZero() {
			_ = tasks.MarkRead(ctx, r.ID)
		}
	}
	if args.MarkRead {
		notify.Send(os.Getenv("RELAY_NOTIFY"), notify.Inbox)
	}
	return strings.TrimSpace(out.String()), nil
}

func (b *cliMCPBackend) Report(ctx context.Context, args mcpserver.ReportArgs) (string, error) {
	if b.sessionID == "" || b.taskID == "" || b.attemptID == "" {
		return "", errors.New("this session was not started for a delegated task")
	}
	text := strings.TrimSpace(args.Text)
	if text == "" {
		return "", errors.New("report text is required")
	}
	database, err := storage.DefaultPath()
	if err != nil {
		return "", err
	}
	store, err := storage.Open(ctx, database)
	if err != nil {
		return "", err
	}
	defer store.Close()
	tasks := &task.Tasks{Store: store}
	worker := task.Worker{Session: b.sessionID, Task: b.taskID, Attempt: b.attemptID}
	var stored bool
	switch args.Kind {
	case "complete":
		_, stored, err = tasks.Complete(ctx, worker, text)
	case "findings":
		_, stored, err = tasks.Findings(ctx, worker, text)
	case "block":
		_, stored, err = tasks.Block(ctx, worker, text)
	case "fail":
		_, stored, err = tasks.Fail(ctx, worker, text)
	default:
		return "", fmt.Errorf("unknown report kind %q (use complete, findings, block, or fail)", args.Kind)
	}
	if err != nil {
		return "", err
	}
	notify.Send(os.Getenv("RELAY_NOTIFY"), notify.Inbox)
	if !stored {
		return "Already recorded.", nil
	}
	return fmt.Sprintf("Recorded %s for task %s.", args.Kind, b.taskID), nil
}
