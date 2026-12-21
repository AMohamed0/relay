package desktop

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/session/sessiontest"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
)

func TestManualIncidentActionsRespectConfirmationAndAutopilotOff(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	core := coretest.Start(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "relay.db")
	store, err := storage.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	binDir := filepath.Join(dir, "bin")
	_ = os.MkdirAll(binDir, 0o755)
	stub := "#!/bin/sh\nsleep 600\n"
	for _, name := range []string{"claude", "codex", "agy"} {
		_ = os.WriteFile(filepath.Join(binDir, name), []byte(stub), 0o755)
	}
	workDir, _ := filepath.EvalSymlinks(t.TempDir())
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.email", "sam@example.com"}, {"config", "user.name", "Sam"}} {
		cmd := exec.Command(gitBin, append([]string{"-C", workDir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	_ = os.WriteFile(filepath.Join(workDir, "main.go"), []byte("package main\n"), 0o644)
	_ = exec.Command(gitBin, "-C", workDir, "add", ".").Run()
	_ = exec.Command(gitBin, "-C", workDir, "commit", "-q", "-m", "init").Run()

	now := time.Now()
	if err := store.CreateWorkspace(ctx, storage.Workspace{ID: "w1", Name: "Repo", Path: workDir, Created: now, Trusted: true}); err != nil {
		t.Fatal(err)
	}
	_ = store.CreateSession(ctx, storage.Session{ID: "parent", Workspace: "w1", Provider: "claude", Title: "Parent", Mode: "manual", Created: now})

	launcher := &session.Launcher{
		Host:     sessiontest.Direct,
		Store:    store,
		Socket:   core.Socket,
		Reporter: "/Applications/Relay.app/Contents/Helpers/relay",
		Database: dbPath,
		Support:  filepath.Join(dir, "support"),
		Executable: func(name string) (string, error) {
			if name == "git" {
				return gitBin, nil
			}
			return filepath.Join(binDir, name), nil
		},
	}
	backend := &Backend{Store: store, Socket: core.Socket, Launcher: launcher, Emit: func(string, any) {}}
	tasksSvc := &Tasks{Backend: backend}

	// Delegate a worker and kill it without any saved conversation history.
	t1, err := (&task.Tasks{Store: store, Launcher: launcher}).Delegate(ctx, task.Request{
		Parent: "parent", Provider: "claude", Text: "Build feature", Writes: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	att, _ := store.Attempt(ctx, t1.Attempt)
	client, _ := terminal.Dial(ctx, core.Socket)
	defer client.Close()
	live, _ := client.List(ctx, map[string]string{terminal.LabelSession: att.Session})
	for _, term := range live {
		_, _ = client.Kill(ctx, term.Address)
		for range 100 {
			if got, err := client.Get(ctx, term.Address); err == nil && !got.Live() {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if n, err := (&task.Tasks{Store: store, Launcher: launcher}).ReconcileExits(ctx); err != nil || n != 1 {
		t.Fatalf("ReconcileExits = %d, %v", n, err)
	}

	// Missing history requires confirm=true before launching.
	list, err := tasksSvc.Incidents(ctx)
	if err != nil || len(list) != 1 || !list[0].MissingHistory || !list[0].RequiresConfirm || !list[0].CanResume {
		t.Fatalf("unexpected incident list: %+v (%v)", list, err)
	}
	if _, err := tasksSvc.ResumeIncident(ctx, list[0].ID, false); err == nil || !strings.Contains(err.Error(), "Confirm") {
		t.Fatalf("expected confirmation required for missing history, got %v", err)
	}
	// With confirm=true, a fresh attempt starts cleanly.
	started, err := tasksSvc.ResumeIncident(ctx, list[0].ID, true)
	if err != nil || !started.Live {
		t.Fatalf("confirmed ResumeIncident = %+v, %v", started, err)
	}

	// Uncertain side effects with saved conversation ALSO require confirm=true.
	_, _ = store.Record(ctx, started.ID, events.Event{Kind: events.SessionStarted, Provider: "claude", Session: "conv-2", Digest: "d-conv-2"}, now)
	live2, _ := client.List(ctx, map[string]string{terminal.LabelSession: started.ID})
	for _, term := range live2 {
		_, _ = client.Kill(ctx, term.Address)
		for range 100 {
			if got, err := client.Get(ctx, term.Address); err == nil && !got.Live() {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	incUnsafe, _, _ := store.RecordIncident(ctx, storage.Incident{
		Key: "exit:unsafe-test", Workspace: "w1", Task: t1.ID, Session: started.ID,
		Kind: storage.IncidentWorkerExit, Status: storage.IncidentOpen,
		Title: "Unsafe exit", Detail: "May have pushed", UncertainSideEffects: true, Created: now,
	})
	if _, err := tasksSvc.ResumeIncident(ctx, incUnsafe.ID, false); err == nil || !strings.Contains(err.Error(), "Confirm") {
		t.Fatalf("expected confirmation required for uncertain side effects, got %v", err)
	}
	resumed, err := tasksSvc.ResumeIncident(ctx, incUnsafe.ID, true)
	if err != nil || !resumed.Live {
		t.Fatalf("confirmed unsafe ResumeIncident = %+v, %v", resumed, err)
	}

	// Stop worker and test manual FixPRIncident & AddressPRFeedback.
	live3, _ := client.List(ctx, map[string]string{terminal.LabelSession: resumed.ID})
	for _, term := range live3 {
		_, _ = client.Kill(ctx, term.Address)
		for range 100 {
			if got, err := client.Get(ctx, term.Address); err == nil && !got.Live() {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	prInc, _, _ := store.RecordIncident(ctx, storage.Incident{
		Key: "pr:acme/relay#99:fail:sha1:xyz", Workspace: "w1", Task: t1.ID,
		Kind: storage.IncidentPRFailing, Status: storage.IncidentOpen,
		Title: "PR #99 · Checks failing", Detail: "unit-tests failed",
		PRRepo: "acme/relay", PRNumber: 99, PRHead: "sha1", PRURL: "https://github.com/acme/relay/pull/99", Created: now,
	})
	if _, err := tasksSvc.FixPRIncident(ctx, prInc.ID); err == nil {
		t.Fatal("unlinked PR launched a worker")
	}
	if _, err := store.LinkPR(ctx, storage.LinkedPR{Task: t1.ID, Workspace: "w1", Repo: prInc.PRRepo, Number: prInc.PRNumber, HeadSHA: prInc.PRHead, State: "OPEN"}); err != nil {
		t.Fatal(err)
	}
	fixed, err := tasksSvc.FixPRIncident(ctx, prInc.ID)
	if err != nil || !fixed.Live {
		t.Fatalf("FixPRIncident = %+v, %v", fixed, err)
	}
}
