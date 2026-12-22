package main

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/storage"
)

// A session's folder is set up once, with the person's own command, and only
// when it is a worktree Relay made for that session in a trusted workspace.
func TestSetupIsForANewWorktreeOfATrustedWorkspaceOnly(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	tree, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := t.TempDir()
	if err := store.CreateWorkspace(ctx, storage.Workspace{ID: "w-1", Name: "Work", Path: "/work", Created: taskTime}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, storage.Session{ID: "parent", Workspace: "w-1", Provider: "claude", Title: "Plan", Mode: "manual", Created: taskTime}); err != nil {
		t.Fatal(err)
	}
	writer := storage.Task{ID: "task-1", Workspace: "w-1", Parent: "parent", Provider: "codex", Text: "Fix it", Worktree: tree, Attempt: "attempt-1", Created: taskTime}
	if err := store.CreateDelegation(ctx, writer, workerSession("worker-1"), "relay/task-1"); err != nil {
		t.Fatal(err)
	}
	reader := storage.Task{ID: "task-2", Workspace: "w-1", Parent: "parent", Provider: "codex", Text: "Read it", Attempt: "attempt-2", Created: taskTime}
	if err := store.CreateDelegation(ctx, reader, workerSession("worker-2"), ""); err != nil {
		t.Fatal(err)
	}

	if got := setupFor(ctx, store, "worker-1", tree); got != nil {
		t.Errorf("a workspace without a setup command = %+v", got)
	}
	if err := store.SetWorkspaceSetup(ctx, "w-1", "npm ci"); err != nil {
		t.Fatal(err)
	}
	if got := setupFor(ctx, store, "worker-1", tree); got != nil {
		t.Errorf("an untrusted workspace = %+v", got)
	}
	if err := store.TrustWorkspace(ctx, "w-1", time.Now()); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ session, dir string }{
		"a session that only reads":  {"worker-2", tree},
		"a host outside its folder":  {"worker-1", elsewhere},
		"the checkout's own session": {"parent", tree},
	} {
		if got := setupFor(ctx, store, c.session, c.dir); got != nil {
			t.Errorf("%s = %+v, want no setup", name, got)
		}
	}
	got := setupFor(ctx, store, "worker-1", tree)
	if got == nil || got.Command != "npm ci" || got.Dir != tree {
		t.Fatalf("the new worktree = %+v, want npm ci in %s", got, tree)
	}
	if err := got.Done(); err != nil {
		t.Fatal(err)
	}
	if again := setupFor(ctx, store, "worker-1", tree); again != nil {
		t.Errorf("a folder already set up = %+v, want it left alone", again)
	}
}

// signedOutAgy greets, and opens no session because nobody is signed in.
const signedOutAgy = `#!/bin/sh
read -r greeting
echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}'
read -r opening
echo '{"jsonrpc":"2.0","id":2,"error":{"code":-32000,"message":"Authentication required"}}'
while read -r line; do :; done
`

// With nobody signed in, the person is told to send their message again, so
// the copy Relay keeps must not be sent after theirs. What the person was not
// asked to send again stays waiting.
func TestASignedOutAntigravityLeavesNoFirstMessageToSendTwice(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir := t.TempDir()
	relay, agy := buildReporter(t, ctx, dir), filepath.Join(dir, "agy")
	if err := os.WriteFile(agy, []byte(signedOutAgy), 0o755); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "relay.db")
	store, err := storage.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateWorkspace(ctx, storage.Workspace{ID: "w-1", Name: "Work", Path: dir, Created: taskTime}); err != nil {
		t.Fatal(err)
	}
	// Short, as a socket's path has to be.
	chats, err := os.MkdirTemp("/tmp", "chats")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(chats)
	const message = "Add a changelog entry"
	for id, one := range map[string]struct {
		args, env []string
		want      string
	}{
		"new":     {want: ""},
		"worker":  {env: []string{"RELAY_TASK=task-1", "RELAY_ATTEMPT=attempt-1"}, want: message},
		"resumed": {args: []string{"-resume", "conv-1"}, want: message},
	} {
		if err := store.CreateSession(ctx, storage.Session{ID: id, Workspace: "w-1", Provider: "antigravity", Title: "Changelog", Mode: "accept-edits", Prompt: message, Created: taskTime}); err != nil {
			t.Fatal(err)
		}
		running, stop := context.WithCancel(ctx)
		cmd := exec.CommandContext(running, relay, append([]string{"host", "antigravity", "-executable", agy, "-mode", "accept-edits"}, one.args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), append(one.env, "RELAY_DB="+db, "RELAY_SESSION="+id, "RELAY_CHATS="+chats)...)
		cmd.WaitDelay = 5 * time.Second
		screen, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		// The host tells the core of the error once it has dealt with the message.
		said, err := bufio.NewReader(screen).ReadString('\\')
		if !strings.Contains(said, "state=error") {
			t.Errorf("%s: the host said %q, %v; want an error", id, said, err)
		}
		stop()
		_ = cmd.Wait()
		if now, err := store.Session(ctx, id); err != nil || now.Prompt != one.want {
			t.Errorf("%s: the waiting message is %q, %v; want %q", id, now.Prompt, err, one.want)
		}
	}
}
