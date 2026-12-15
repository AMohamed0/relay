package desktop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/terminal"
)

func TestCheckpointsNeedANextStepAndAcknowledgementsSayWhy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	handoffs := &Handoffs{Backend: b.backend}
	started, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Checkpoints", Mode: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handoffs.SaveCheckpoint(ctx, CheckpointRequest{Session: started.ID, Objective: "Tidy", Decisions: "None"}); err == nil || !strings.Contains(err.Error(), "next") {
		t.Errorf("a checkpoint without a next step: %v, want it to say what is missing", err)
	}
	if err := handoffs.Acknowledge(ctx, started.ID, 1); err == nil || !strings.Contains(err.Error(), "not waiting") {
		t.Errorf("acknowledging a checkpoint nobody handed over: %v, want it said in plain words", err)
	}
}

func TestWorkGoesToAnotherProviderAndBackOnlyOnApproval(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	find := b.backend.Launcher.Executable
	b.backend.Launcher.Executable = func(name string) (string, error) {
		if name == "git" {
			return git, nil
		}
		return find(name)
	}
	folder := b.workspace.Path
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(git, append([]string{"-C", folder, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, "plan.md"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q", "-b", "feat/recovery")
	write("first\n")
	run("add", ".")
	run("commit", "-q", "-m", "start")
	write("first\nsecond\n")

	watching, stop := context.WithCancel(ctx)
	defer stop()
	go Watch(watching, b.sessions)
	client, err := terminal.Dial(ctx, b.backend.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	screens, handoffs := &Screens{Backend: b.backend}, &Handoffs{Backend: b.backend}

	// The first session reports its status as the real tools do, and is at rest.
	first, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "antigravity", Title: "Session recovery", Mode: "accept-edits"})
	if err != nil {
		t.Fatal(err)
	}
	b.change(t, "the provider's own prompt", func(s Session) bool { return s.ID == first.ID && s.Status == "blocked" })
	view, err := screens.Open(ctx, first.ID, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer screens.Close(view)
	if err := screens.Type(ctx, view, []byte("yes\r")); err != nil {
		t.Fatal(err)
	}
	b.change(t, "the first session at rest", func(s Session) bool { return s.ID == first.ID && s.Status == "idle" })
	if w, err := handoffs.Work(ctx, first.ID); err != nil || !w.Holds || len(w.Checkpoints) != 0 {
		t.Fatalf("before any handoff: %+v, %v; want the session holding its work with no checkpoint yet", w, err)
	}

	// A preview moves nothing. With no checkpoint yet, Relay puts one together from Git.
	preview, err := handoffs.Preview(ctx, HandoffRequest{Session: first.ID, Provider: "codex", Mode: "workspace-write"})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Checkpoint != 1 || preview.Branch != "feat/recovery" || preview.Provider != "codex" || !strings.Contains(preview.Text, "plan.md") || preview.Return {
		t.Fatalf("preview = %+v, want checkpoint 1 on the branch with the changed file", preview)
	}
	if all, err := b.sessions.List(ctx); err != nil || len(all) != 1 || all[0].Parked {
		t.Fatalf("after a preview: %+v, %v; want only the first session, still holding its work", all, err)
	}
	// The work changes before the person says yes: what they read is no longer what would be sent.
	write("first\nsecond\nthird\n")
	if _, err := handoffs.Approve(ctx, preview.ID); err == nil || !strings.HasPrefix(err.Error(), "The work changed since this preview") {
		t.Fatalf("approving a stale preview: %v, want a plain refusal", err)
	}
	preview, err = handoffs.Preview(ctx, HandoffRequest{Session: first.ID, Provider: "codex", Mode: "workspace-write"})
	if err != nil || preview.Checkpoint != 2 {
		t.Fatalf("a fresh preview = %+v, %v; want a new checkpoint for the work as it is now", preview, err)
	}
	second, err := handoffs.Approve(ctx, preview.ID)
	if err != nil {
		t.Fatal(err)
	}
	if second.Provider != "codex" || !second.Live || second.Parked || second.Title != "Session recovery" {
		t.Fatalf("the receiver = %+v, want a running Codex session that holds the work", second)
	}
	parked, err := b.sessions.current(ctx, first.ID)
	if err != nil || !parked.Parked || !parked.Live {
		t.Fatalf("the first session after handing off: %+v, %v; want it parked with its program still there", parked, err)
	}
	// The parked session's screen is still shown, and takes no typing: the
	// receiver is the only one that writes in the folder now.
	if err := screens.Type(ctx, view, []byte("carry on\r")); !errors.Is(err, ErrParked) {
		t.Errorf("typing into the parked session gave %v, want it refused", err)
	}
	if stored, err := b.backend.Store.Session(ctx, second.ID); err != nil || stored.Prompt != preview.Text {
		t.Errorf("the receiver's first message is %q, %v; want exactly the text that was approved", stored.Prompt, err)
	}
	if _, err := handoffs.Preview(ctx, HandoffRequest{Session: first.ID, Provider: "claude", Mode: "manual"}); err == nil || !strings.HasPrefix(err.Error(), "This session no longer holds the work") {
		t.Errorf("a parked session handing on: %v, want a plain refusal", err)
	}

	// The way back. The stand-in for Codex never reports, so it cannot be shown to have stopped.
	back, err := handoffs.PreviewReturn(ctx, first.ID)
	if err != nil || !back.Return || back.Sender != second.ID || back.Provider != "antigravity" {
		t.Fatalf("the return preview = %+v, %v", back, err)
	}
	if _, err := handoffs.Approve(ctx, back.ID); err == nil || !strings.Contains(err.Error(), "Nothing was moved") {
		t.Fatalf("a return while the holder may still be writing: %v, want a refusal that says nothing moved", err)
	}
	if _, err := client.Kill(ctx, second.Terminal); err != nil {
		t.Fatal(err)
	}
	b.change(t, "the second session stopped", func(s Session) bool { return s.ID == second.ID && !s.Live })
	returned, err := handoffs.Approve(ctx, back.ID)
	if err != nil {
		t.Fatal(err)
	}
	if returned.ID != first.ID || returned.Parked {
		t.Fatalf("returned to %+v, want the first session holding the work again", returned)
	}
	// Its program was still running and at rest, so the message is typed at once, and once.
	deadline := time.Now().Add(15 * time.Second)
	for {
		read, err := client.Read(ctx, first.Terminal)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(read.Text, "heard ") && strings.Contains(read.Text, "plan.md") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the return never reached the first session; its screen:\n%s", read.Text)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if stored, err := b.backend.Store.Session(ctx, first.ID); err != nil || stored.Prompt != "" {
		t.Errorf("after the return was typed, a message still waits: %q, %v", stored.Prompt, err)
	}
	w, err := handoffs.Work(ctx, first.ID)
	if err != nil || !w.Holds || len(w.Checkpoints) < 2 {
		t.Errorf("after the return: %+v, %v; want the first session holding the work with its checkpoints", w, err)
	}
}
