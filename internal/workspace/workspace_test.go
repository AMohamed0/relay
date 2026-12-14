package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/storage"
)

func TestResolveReadsWhatThePersonTyped(t *testing.T) {
	const home = "/Users/sam"
	for _, c := range []struct {
		request    Request
		path, name string
		err        error
	}{
		{Request{Folder: "~/Developer", Create: true, Name: "Atlas"}, "/Users/sam/Developer/Atlas", "Atlas", nil},
		{Request{Folder: " ~/Developer/ ", Create: true, Name: " Atlas "}, "/Users/sam/Developer/Atlas", "Atlas", nil},
		{Request{Folder: "/work/relay/"}, "/work/relay", "relay", nil},
		{Request{Folder: "~"}, "/Users/sam", "sam", nil},
		{Request{Folder: "Developer", Create: true, Name: "Atlas"}, "", "", ErrPath},
		{Request{Folder: "~sam/Developer"}, "", "", ErrPath},
		{Request{Folder: "/work/../etc"}, "", "", ErrPath},
		{Request{Folder: "/work//relay"}, "", "", ErrPath},
		{Request{Folder: "~/Developer", Create: true, Name: "a/b"}, "", "", ErrName},
		{Request{Folder: "~/Developer", Create: true, Name: "a:b"}, "", "", ErrName},
		{Request{Folder: "~/Developer", Create: true, Name: ".."}, "", "", ErrName},
		{Request{Folder: "~/Developer", Create: true}, "", "", ErrName},
	} {
		path, name, err := Resolve(home, c.request)
		if path != c.path || name != c.name || !errors.Is(err, c.err) {
			t.Errorf("%+v: got %q, %q, %v; want %q, %q, %v", c.request, path, name, err, c.path, c.name, c.err)
		}
	}
}

func TestAddCreatesOrOpensAFolder(t *testing.T) {
	ctx := context.Background()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.UnixMilli(1_797_165_000_000)

	// A new folder, with the folders above it made as needed.
	atlas, err := Add(ctx, store, home, Request{Folder: "~/Developer", Create: true, Name: "Atlas"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if atlas.Name != "Atlas" || atlas.Path != filepath.Join(home, "Developer", "Atlas") || atlas.ID == "" {
		t.Errorf("created %+v", atlas)
	}
	if info, err := os.Stat(atlas.Path); err != nil || !info.IsDir() {
		t.Errorf("the new folder: %v, %v", info, err)
	}
	// An existing folder is opened in place and nothing in it changes.
	existing := filepath.Join(home, "old-project")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(existing, "notes.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	opened, err := Add(ctx, store, home, Request{Folder: existing}, now)
	if err != nil || opened.Name != "old-project" || opened.Path != existing {
		t.Fatalf("opened %+v, %v", opened, err)
	}
	if entries, _ := os.ReadDir(existing); len(entries) != 1 {
		t.Errorf("opening a folder changed what is in it: %v", entries)
	}

	link := filepath.Join(home, "shortcut")
	if err := os.Symlink(existing, link); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, "a-file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		request Request
		want    error
	}{
		"a new folder where one already is":  {Request{Folder: "~/Developer", Create: true, Name: "Atlas"}, ErrTaken},
		"a new folder over a stranger's":     {Request{Folder: "~", Create: true, Name: "a-file"}, ErrExists},
		"the same name in another place":     {Request{Folder: "~", Create: true, Name: "atlas"}, ErrTaken},
		"the same folder by another name":    {Request{Folder: link}, ErrTaken},
		"an existing folder that is missing": {Request{Folder: "~/nowhere"}, ErrAbsent},
		"a file":                             {Request{Folder: file}, ErrAbsent},
	} {
		if _, err := Add(ctx, store, home, c.request, now); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "atlas")); err == nil && filepath.Join(home, "atlas") != atlas.Path {
		t.Error("a refused workspace still had its folder created")
	}
	all, err := store.Workspaces(ctx)
	if err != nil || len(all) != 2 {
		t.Errorf("workspaces = %+v, %v; want the two that were accepted", all, err)
	}
}

// A workspace is removed from Relay only once its sessions have ended. The
// folder is left alone, and opening it again brings the same workspace back
// with Autopilot off.
func TestARemovedWorkspaceLeavesItsFolderAndComesBack(t *testing.T) {
	ctx := context.Background()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.UnixMilli(1_797_165_000_000)
	atlas, err := Add(ctx, store, home, Request{Folder: "~/Developer", Create: true, Name: "Atlas"}, now)
	if err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(atlas.Path, "notes.txt")
	if err := os.WriteFile(notes, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.SetAutopilot(ctx, atlas.ID, true); err != nil {
		t.Fatal(err)
	}
	session := storage.Session{ID: "s-1", Workspace: atlas.ID, Provider: "claude", Title: "Plan", Mode: "manual", Created: now}
	if err := store.CreateSession(ctx, session); err != nil {
		t.Fatal(err)
	}

	// With a session that has not ended, it stays.
	if err := store.RemoveWorkspace(ctx, atlas.ID, now); !errors.Is(err, storage.ErrInUse) {
		t.Fatalf("removing a workspace with a session: %v, want ErrInUse", err)
	}
	if err := store.EndSession(ctx, session.ID, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveWorkspace(ctx, atlas.ID, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if left, err := store.Workspaces(ctx); err != nil || len(left) != 0 {
		t.Errorf("after removing: %+v, %v; want no workspace listed", left, err)
	}
	if kept, err := os.ReadFile(notes); err != nil || string(kept) != "keep" {
		t.Errorf("the folder's file: %q, %v; want it untouched", kept, err)
	}
	if err := store.RemoveWorkspace(ctx, atlas.ID, now); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("removing it twice: %v, want ErrNotFound", err)
	}
	// Its name is free for another folder meanwhile.
	if _, err := Add(ctx, store, home, Request{Folder: "~/Other", Create: true, Name: "Atlas"}, now); err != nil {
		t.Errorf("the removed workspace's name for another folder: %v", err)
	}

	// Opening the folder again is the same workspace, under the folder's name, asking first again.
	back, err := Add(ctx, store, home, Request{Folder: "~/Developer/Atlas"}, now.Add(time.Hour))
	if !errors.Is(err, ErrTaken) {
		t.Fatalf("coming back under a name now in use: %+v, %v; want ErrTaken", back, err)
	}
	if err := os.Rename(filepath.Join(home, "Developer", "Atlas"), filepath.Join(home, "Developer", "Maps")); err != nil {
		t.Fatal(err)
	}
	if moved, err := Add(ctx, store, home, Request{Folder: "~/Developer/Maps"}, now.Add(time.Hour)); err != nil || moved.ID == atlas.ID {
		t.Errorf("a moved folder: %+v, %v; want a new workspace", moved, err)
	}
	if err := os.Rename(filepath.Join(home, "Developer", "Maps"), filepath.Join(home, "Developer", "Atlas")); err != nil {
		t.Fatal(err)
	}
	listed, err := store.Workspaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range listed {
		if one.Name == "Atlas" {
			if err := store.RemoveWorkspace(ctx, one.ID, now); err != nil {
				t.Fatal(err)
			}
		}
	}
	back, err = Add(ctx, store, home, Request{Folder: "~/Developer/Atlas"}, now.Add(time.Hour))
	if err != nil || back.ID != atlas.ID || back.Name != "Atlas" || back.Autopilot {
		t.Errorf("came back as %+v, %v; want workspace %s with Autopilot off", back, err, atlas.ID)
	}
}
