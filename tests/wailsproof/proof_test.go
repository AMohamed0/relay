package main

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
)

// line is one report printed by the proof program.
type line struct {
	Ready *int `json:"ready"`
	Seen  *struct {
		ID       string `json:"id"`
		Terminal string `json:"terminal"`
		Live     bool   `json:"live"`
		Reason   string `json:"reason"`
		ExitCode *int   `json:"exitCode"`
		Signal   *int   `json:"signal"`
	} `json:"seen"`
	Typed bool   `json:"typed"`
	Watch string `json:"watch"`
}

// TestSessionChangeReachesTypeScriptTyped builds the proof program and its
// page from scratch and runs them against a throwaway core. A session that
// starts and one that is killed must each arrive in TypeScript through the
// generated types, and come back to Go as the same typed value.
//
// It installs the page's build tools with npm and starts a hidden app, so it
// runs only when RELAY_PROOF_WAILS is set.
func TestSessionChangeReachesTypeScriptTyped(t *testing.T) {
	if os.Getenv("RELAY_PROOF_WAILS") == "" {
		t.Skip("set RELAY_PROOF_WAILS=1 to run the typed event proof")
	}
	wails, err := exec.LookPath("wails3")
	if err != nil {
		gopath, _ := exec.Command("go", "env", "GOPATH").Output()
		wails = filepath.Join(string(gopath[:max(len(gopath)-1, 0)]), "bin", "wails3")
		if _, err := os.Stat(wails); err != nil {
			t.Skip("wails3 is not installed")
		}
	}
	core := coretest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	run := func(dir, name string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = dir
		// Go 1.27 targets macOS 13. Building the C parts for the same release keeps the linker quiet.
		cmd.Env = append(os.Environ(), "MACOSX_DEPLOYMENT_TARGET=13.0", "CGO_CFLAGS=-mmacosx-version-min=13.0", "CGO_LDFLAGS=-mmacosx-version-min=13.0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
	}
	// The types come from the Go code, the page is checked against them, and
	// only then is anything built. A page that misreads a field stops here.
	run(".", wails, "generate", "bindings", "-ts", "-d", "frontend/bindings", "-f", "-tags wailsproof")
	if _, err := os.Stat("frontend/node_modules"); err != nil {
		run("frontend", "npm", "ci", "--no-audit", "--no-fund")
	}
	run("frontend", "npm", "run", "build")
	program := filepath.Join(t.TempDir(), "wailsproof")
	run(".", "go", "build", "-tags", "wailsproof,production", "-trimpath", "-o", program, ".")

	client := core.Dial(ctx, t)
	defer client.Close()
	work := t.TempDir()
	database := filepath.Join(t.TempDir(), "relay.db")
	store, err := storage.Open(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateWorkspace(ctx, storage.Workspace{ID: "w-1", Name: "Proof", Path: work, Created: time.Now()}); err != nil {
		t.Fatal(err)
	}
	session := func(id string) terminal.Terminal {
		t.Helper()
		stored := storage.Session{ID: id, Workspace: "w-1", Provider: "claude", Title: id, Mode: "manual", Created: time.Now()}
		if err := store.CreateSession(ctx, stored); err != nil {
			t.Fatal(err)
		}
		started, err := client.Run(ctx, terminal.RunParams{
			Argv: []string{"/bin/sleep", "600"}, Cwd: work,
			Labels: map[string]string{terminal.LabelSession: id},
		})
		if err != nil {
			t.Fatal(err)
		}
		return started
	}
	session("proof-1")

	app := exec.CommandContext(ctx, program)
	app.Env = append(os.Environ(), "RELAY_PROOF_SOCKET="+core.Socket, "RELAY_DB="+database)
	app.Stderr = os.Stderr
	stdout, err := app.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		app.Process.Kill()
		app.Wait()
	})
	lines := make(chan line, 64)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			var l line
			if json.Unmarshal(scanner.Bytes(), &l) == nil {
				lines <- l
			}
		}
	}()
	// next waits for a report that settles the question.
	next := func(what string, settles func(line) bool) line {
		t.Helper()
		timeout := time.After(45 * time.Second)
		for {
			select {
			case l, open := <-lines:
				if !open {
					t.Fatalf("the proof program stopped before %s", what)
				}
				if l.Watch != "" {
					t.Fatalf("the proof program lost the core before %s: %s", what, l.Watch)
				}
				if settles(l) {
					return l
				}
			case <-timeout:
				t.Fatalf("the page never reported %s", what)
			}
		}
	}

	// The page asks for the sessions through a bound method when it opens.
	if ready := next("that it opened", func(l line) bool { return l.Ready != nil }); *ready.Ready != 1 {
		t.Errorf("the page listed %d sessions when it opened, want the 1 already running", *ready.Ready)
	}
	second := session("proof-2")
	started := next("the session that started", func(l line) bool { return l.Seen != nil && l.Seen.ID == "proof-2" })
	if !started.Typed || !started.Seen.Live || started.Seen.Terminal != second.Address {
		t.Errorf("the session that started came back as %+v (typed: %v), want it live on %s", *started.Seen, started.Typed, second.Address)
	}
	if err := syscall.Kill(second.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	ended := next("the session that was killed", func(l line) bool { return l.Seen != nil && l.Seen.ID == "proof-2" && !l.Seen.Live })
	if !ended.Typed || ended.Seen.Reason != "exited" || ended.Seen.ExitCode != nil || ended.Seen.Signal == nil || *ended.Seen.Signal != int(syscall.SIGKILL) {
		t.Errorf("the killed session came back as %+v (typed: %v), want exited on signal 9 with no exit code", *ended.Seen, ended.Typed)
	}
}
