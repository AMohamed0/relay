package main

import (
	"context"
	"path/filepath"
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
