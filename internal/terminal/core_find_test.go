package terminal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeTool writes an executable that answers --version with the given line.
func fakeTool(t *testing.T, dir, name, version string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho '"+version+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFindCore(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	path := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", path)
	t.Setenv("RELAY_HC", "")

	if _, err := FindCore(ctx); !errors.Is(err, ErrNoCore) {
		t.Fatalf("with nothing installed: err = %v, want ErrNoCore", err)
	}

	// Another tool that happens to be called hc must not be mistaken for the core.
	fakeTool(t, path, "hc", "herbstclient 0.9")
	if _, err := FindCore(ctx); !errors.Is(err, ErrNoCore) {
		t.Fatalf("with a foreign hc on PATH: err = %v, want ErrNoCore", err)
	}

	installed := fakeTool(t, filepath.Join(home, ".local", "bin"), "herdr-core", "hc 0.1.23")
	if got, err := FindCore(ctx); err != nil || got != installed {
		t.Fatalf("installer location: got %q, %v; want %q", got, err, installed)
	}

	onPath := fakeTool(t, path, "herdr-core", "hc 0.1.23")
	if got, err := FindCore(ctx); err != nil || got != onPath {
		t.Fatalf("PATH comes first: got %q, %v; want %q", got, err, onPath)
	}

	explicit := fakeTool(t, t.TempDir(), "core", "hc 0.2.0")
	t.Setenv("RELAY_HC", explicit)
	if got, err := FindCore(ctx); err != nil || got != explicit {
		t.Fatalf("RELAY_HC wins: got %q, %v; want %q", got, err, explicit)
	}
	t.Setenv("RELAY_HC", filepath.Join(path, "hc"))
	if _, err := FindCore(ctx); !errors.Is(err, ErrNoCore) {
		t.Fatalf("RELAY_HC naming another tool: err = %v, want ErrNoCore", err)
	}
}

func TestRuntimeRefusesAFolderTooLongForASocket(t *testing.T) {
	long := Runtime{Bin: "/usr/bin/true", Dir: "/" + strings.Repeat("deep/", 20), Session: "relay"}
	if err := long.Start(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Errorf("Start = %v, want a refusal that names the length", err)
	}
}
