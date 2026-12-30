package desktop

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/terminal"
)

// versioned is a stand-in provider that says its version, read from a file
// beside it, and is otherwise at rest until it hears a line.
const versioned = `#!/bin/sh
if [ "$1" = "--version" ]; then cat "$(dirname "$0")/agy.version"; exit 0; fi
say() { printf '\033]7501;state=%s\033\\' "$1"; }
echo "started $*"
say idle
while read line; do
  say working
  echo "heard $line"
  say idle
done
`

func TestASessionAtRestMovesToANewerProgram(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	agy, err := b.backend.Launcher.Executable("agy")
	if err != nil {
		t.Fatal(err)
	}
	// Under a name of its own, so the program is not taken for one an older Relay started directly.
	bin := filepath.Join(filepath.Dir(agy), "agy-host")
	b.backend.Launcher.Executable = func(name string) (string, error) {
		if name == "agy" {
			return bin, nil
		}
		return filepath.Join(filepath.Dir(agy), name), nil
	}
	install := func(version string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(filepath.Dir(bin), "agy.version"), []byte(version+" (agy)\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(bin, []byte(versioned), 0o755); err != nil {
		t.Fatal(err)
	}
	install("1.6.1")
	shows := chat.Snapshot{State: chat.State{Status: chat.StatusIdle}, Around: &chat.Around{Tasks: []chat.BackgroundTask{{ID: "t1", Label: "Run the dev server"}}}}
	b.backend.HostShows = func(context.Context, string) (chat.Snapshot, error) { return shows, nil }
	client, err := terminal.Dial(ctx, b.backend.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	one, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "antigravity", Title: "Parser", Mode: "accept-edits"})
	if err != nil {
		t.Fatal(err)
	}
	// The core's own reports are not followed here, so nothing moves but what the test asks.
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if now, err := b.sessions.current(ctx, one.ID); err == nil && now.Status == "idle" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the provider never came to rest")
		}
	}
	// What the session's host records as it starts the program.
	if err := b.backend.Store.SetSessionVersion(ctx, one.ID, "1.6.1"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.backend.Store.Record(ctx, one.ID, events.Event{Kind: events.SessionStarted, Provider: "antigravity", Session: "conv-1", Digest: "d-conv-1"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	// A newer program is when new models appear, so its models are asked for again then, and only then.
	asked := 0
	b.backend.ModelReaders = map[string]ModelReader{"antigravity": func(_ context.Context, executable string) (models.List, error) {
		asked++
		out, err := exec.Command(executable, "--version").Output()
		if err != nil {
			return models.List{}, err
		}
		version := strings.Fields(string(out))[0]
		return models.List{Models: []models.Model{{ID: "gemini-" + version, Exact: "gemini-" + version}}, Version: version, Read: time.Now()}, nil
	}}
	providers := &Providers{Backend: b.backend}
	if err := providers.CheckTools(ctx); err != nil {
		t.Fatal(err)
	}
	if asked != 0 {
		t.Errorf("the first reading of the versions asked for models %d times; the regular reading covers it", asked)
	}
	if now, err := b.sessions.current(ctx, one.ID); err != nil || now.Version != "1.6.1" || now.Update != "" {
		t.Fatalf("on the program installed now the session reads %+v, %v; want version 1.6.1 and no update", now, err)
	}

	// A newer program is installed. The session says so, but a background task keeps it where it is.
	install("1.7.0")
	b.backend.tools.read = time.Time{}
	if err := providers.CheckTools(ctx); err != nil {
		t.Fatal(err)
	}
	if list, found, err := b.backend.Store.Models(ctx, "antigravity"); err != nil || !found || list.Version != "1.7.0" || len(list.Models) != 1 || list.Models[0].ID != "gemini-1.7.0" {
		t.Errorf("after 1.7.0 was installed the models read %+v, %v, %v; want the list 1.7.0 gives", list, found, err)
	}
	ready := b.change(t, "that an update is ready", func(s Session) bool { return s.ID == one.ID && s.Update == "1.7.0" })
	b.sessions.moveOn(ctx, one.ID)
	if now, _ := b.sessions.current(ctx, one.ID); now.Terminal != ready.Terminal || !now.Live {
		t.Fatalf("a session with a background task was moved: %+v", now)
	}

	// So does something its last turn left running that is no task the host lists.
	shows.Around, shows.State.Background = nil, true
	b.sessions.moveOn(ctx, one.ID)
	if now, _ := b.sessions.current(ctx, one.ID); now.Terminal != ready.Terminal {
		t.Fatalf("a session that is still at work was moved: %+v", now)
	}

	// With nothing running, it still stays while the person uses it: on
	// screen, or off it only lately.
	shows.State.Background = false
	b.backend.quiet = time.Hour
	b.sessions.Showing([]string{one.ID})
	b.sessions.moveOn(ctx, one.ID)
	if now, _ := b.sessions.current(ctx, one.ID); now.Terminal != ready.Terminal {
		t.Fatalf("a session on screen was moved: %+v", now)
	}
	b.sessions.Showing(nil)
	b.sessions.moveOn(ctx, one.ID)
	if now, _ := b.sessions.current(ctx, one.ID); now.Terminal != ready.Terminal {
		t.Fatalf("a session just taken off screen was moved: %+v", now)
	}

	// Off screen and unchanged for long enough, it moves, carrying on its conversation.
	b.backend.quiet = time.Nanosecond
	b.sessions.moveOn(ctx, one.ID)
	now, err := b.sessions.current(ctx, one.ID)
	if err != nil || now.Terminal == ready.Terminal || !now.Live {
		t.Fatalf("the session at rest reads %+v, %v; want a new program running", now, err)
	}
	moved, err := client.Get(ctx, now.Terminal)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(moved.Argv, " "), "conv-1") {
		t.Errorf("the new program was started with %q, want it to carry on conv-1", moved.Argv)
	}
	// Should the move not take, it is not tried again straight away.
	b.sessions.moveOn(ctx, one.ID)
	if again, _ := b.sessions.current(ctx, one.ID); again.Terminal != now.Terminal {
		t.Errorf("the session was moved twice in a row: %s, then %s", now.Terminal, again.Terminal)
	}
	if _, err := b.sessions.End(ctx, one.ID); err != nil {
		t.Fatal(err)
	}
	gone(t, ctx, one.ID, b.backend.Socket)
}

func TestASessionAnOlderRelayStartedMovesToo(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	agy, err := b.backend.Launcher.Executable("agy")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(filepath.Dir(agy), "agy-host")
	b.backend.Launcher.Executable = func(name string) (string, error) {
		if name == "agy" {
			return bin, nil
		}
		return filepath.Join(filepath.Dir(agy), name), nil
	}
	if err := os.WriteFile(bin, []byte(versioned), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(bin), "agy.version"), []byte("1.7.0 (agy)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.backend.HostShows = func(context.Context, string) (chat.Snapshot, error) {
		return chat.Snapshot{State: chat.State{Status: chat.StatusIdle}}, nil
	}

	// An older Relay's host recorded no version for the program it started.
	one, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "antigravity", Title: "Parser", Mode: "accept-edits"})
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if now, err := b.sessions.current(ctx, one.ID); err == nil && now.Status == "idle" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the provider never came to rest")
		}
	}
	if _, err := b.backend.Store.Record(ctx, one.ID, events.Event{Kind: events.SessionStarted, Provider: "antigravity", Session: "conv-1", Digest: "d-conv-1"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := (&Providers{Backend: b.backend}).CheckTools(ctx); err != nil {
		t.Fatal(err)
	}
	// Started while this app runs, a missing version says nothing about its age.
	b.backend.Opened = time.Now().Add(-time.Hour)
	if now, _ := b.sessions.current(ctx, one.ID); now.Update != "" {
		t.Fatalf("a session started after the app opened, with no version, is marked for %q", now.Update)
	}

	// Started before the app opened, it was an older Relay's, and moves.
	b.backend.Opened = time.Now().Add(time.Hour)
	b.backend.quiet = time.Nanosecond
	before, err := b.sessions.current(ctx, one.ID)
	if err != nil || before.Update != "1.7.0" {
		t.Fatalf("a session an older Relay started reads %+v, %v; want it marked for 1.7.0", before, err)
	}
	b.sessions.moveOn(ctx, one.ID)
	after, err := b.sessions.current(ctx, one.ID)
	if err != nil || after.Terminal == before.Terminal || !after.Live {
		t.Fatalf("the session reads %+v, %v; want a new program running", after, err)
	}
	if _, err := b.sessions.End(ctx, one.ID); err != nil {
		t.Fatal(err)
	}
	gone(t, ctx, one.ID, b.backend.Socket)
}

// conversing is a stand-in for Claude Code in the mode Relay's host starts it
// in. It writes down what it was started with, and changes its permission mode
// and its model when it is told to.
const conversing = `#!/bin/sh
here=$(dirname "$0")
if [ "$1" = "--version" ]; then cat "$here/claude.version"; exit 0; fi
echo "$*" >> "$here/started"
while [ $# -gt 0 ]; do
  case "$1" in
    --permission-mode) mode=$2;;
    --model) model=$2;;
  esac
  shift
done
if [ "$mode" = manual ]; then mode=default; fi
answer() { printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":%s}}\n' "$id" "$1"; }
while read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"subtype":"initialize"'*)
      answer '{"commands":[{"name":"model","description":"Set the model","builtin":true}],"models":[{"value":"haiku","displayName":"Haiku","resolvedModel":"haiku"},{"value":"opus","displayName":"Opus","resolvedModel":"opus"}],"current_permission_mode":"'$mode'"}';;
    *'"subtype":"set_permission_mode"'*)
      mode=$(printf '%s' "$line" | sed -n 's/.*"mode":"\([^"]*\)".*/\1/p')
      answer '{"mode":"'$mode'"}';;
    *'"subtype":"get_settings"'*)
      answer '{"applied":{"model":"'$model'","effort":"high"}}';;
    *'"control_request"'*)
      answer '{}';;
    *'/model opus'*)
      model=opus
      echo '{"type":"assistant","uuid":"l1","local_command_run":{"command":"model","args":"opus","form":"note"},"message":{"id":"m1","content":[{"type":"text","text":"Set model to opus"}]}}'
      echo '{"type":"result","subtype":"success","is_error":false,"result":"ok","uuid":"r1"}';;
  esac
done
`

// A session comes back from Relay's own restart as the person left it, not as
// they started it: here one started without checks and set to ask since.
func TestARestartKeepsTheModeAndModelThePersonChangedTo(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("a session's host tells who connects to it, and lets the app in, only on macOS")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	dir := t.TempDir()
	relay := filepath.Join(dir, "relay")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", relay, "github.com/AMohamed0/relay/cmd/relay").CombinedOutput(); err != nil {
		t.Fatalf("building relay: %v\n%s", err, out)
	}
	claude := filepath.Join(dir, "claude")
	for name, content := range map[string]string{"claude": conversing, "claude.version": "2.1.353 (Claude Code)\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A socket's path has to be short.
	chats, err := os.MkdirTemp("/tmp", "relay")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(chats) })
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	l := b.backend.Launcher
	l.Host, l.Reporter, l.ChatsDir, l.App = nil, relay, chats, self
	l.Env = map[string]string{"HOME": b.home, "PATH": "/usr/bin:/bin"}
	others := l.Executable
	l.Executable = func(name string) (string, error) {
		if name == "claude" {
			return claude, nil
		}
		return others(name)
	}

	one, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Parser", Mode: "bypassPermissions", Model: "haiku"})
	if err != nil {
		t.Fatal(err)
	}
	shows := func(what string, settles func(chat.Snapshot) bool) {
		t.Helper()
		var last chat.Snapshot
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if shown, err := b.backend.hostShows(ctx, one.ID); err == nil {
				if last = shown; settles(shown) {
					return
				}
			}
		}
		t.Fatalf("the session never %s: %+v", what, last)
	}
	in := func(mode, model string) func(chat.Snapshot) bool {
		return func(s chat.Snapshot) bool {
			return atRest(s.State.Status) && s.Modes != nil && s.Modes.Current == mode &&
				slices.ContainsFunc(s.Commands, func(c chat.SlashCommand) bool { return c.Name == "model" && c.Current == model })
		}
	}
	shows("started", in("bypassPermissions", "haiku"))
	c := &Chats{Backend: b.backend}
	defer c.ServiceShutdown()
	view, err := c.Open(ctx, one.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Mode(ctx, view, "default"); err != nil {
		t.Fatal(err)
	}
	if err := c.Slash(ctx, view, "model", "opus"); err != nil {
		t.Fatal(err)
	}
	shows("changed", in("default", "opus"))
	before, err := b.sessions.current(ctx, one.ID)
	if err != nil || before.Mode != "manual" || before.Model != "opus" {
		t.Fatalf("the session reads %+v, %v; want the mode and model it was changed to", before, err)
	}
	if err := os.WriteFile(claude+".version", []byte("2.1.354 (Claude Code)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (&Providers{Backend: b.backend}).CheckTools(ctx); err != nil {
		t.Fatal(err)
	}
	b.backend.quiet = time.Nanosecond
	b.sessions.moveOn(ctx, one.ID)
	shows("came back as it was", in("default", "opus"))
	raw, err := os.ReadFile(filepath.Join(dir, "started"))
	if err != nil {
		t.Fatal(err)
	}
	runs := strings.Split(strings.TrimSpace(string(raw)), "\n")
	// Its command menu is read from a program of its own, once a version.
	runs = slices.DeleteFunc(runs, func(run string) bool { return !strings.HasPrefix(run, "--print") })
	if len(runs) != 2 || !strings.Contains(runs[1], "--resume ") || strings.Contains(runs[1], "bypassPermissions") {
		t.Errorf("Claude Code was started with %q; want it started again, asking", runs)
	}
	if _, err := b.sessions.End(ctx, one.ID); err != nil {
		t.Fatal(err)
	}
	gone(t, ctx, one.ID, b.backend.Socket)
}

// The host an earlier Relay started stores no change of mode, so Relay takes
// it from what that host shows, before it stops it.
func TestASessionMovesInTheModeItsHostShows(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	agy, err := b.backend.Launcher.Executable("agy")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(filepath.Dir(agy), "claude-host")
	b.backend.Launcher.Executable = func(string) (string, error) { return bin, nil }
	for name, content := range map[string]string{"claude-host": versioned, "agy.version": "2.1.354 (Claude Code)\n"} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(bin), name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b.backend.HostShows = func(context.Context, string) (chat.Snapshot, error) {
		return chat.Snapshot{State: chat.State{Status: chat.StatusIdle}, Modes: &chat.Modes{Current: "plan"}}, nil
	}
	one, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Parser", Mode: "bypassPermissions"})
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if now, err := b.sessions.current(ctx, one.ID); err == nil && now.Status == "idle" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the provider never came to rest")
		}
	}
	if err := b.backend.Store.SetSessionVersion(ctx, one.ID, "2.1.353"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.backend.Store.Record(ctx, one.ID, events.Event{Kind: events.SessionStarted, Provider: "claude", Session: "conv-1", Digest: "d-conv-1"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := (&Providers{Backend: b.backend}).CheckTools(ctx); err != nil {
		t.Fatal(err)
	}
	b.backend.quiet = time.Nanosecond
	before, err := b.sessions.current(ctx, one.ID)
	if err != nil {
		t.Fatal(err)
	}
	b.sessions.moveOn(ctx, one.ID)
	after, err := b.sessions.current(ctx, one.ID)
	if err != nil || after.Terminal == before.Terminal || !after.Live {
		t.Fatalf("the session reads %+v, %v; want a new program running", after, err)
	}
	client, err := terminal.Dial(ctx, b.backend.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	moved, err := client.Get(ctx, after.Terminal)
	if err != nil {
		t.Fatal(err)
	}
	if argv := strings.Join(moved.Argv, " "); !strings.Contains(argv, "plan") || strings.Contains(argv, "bypassPermissions") {
		t.Errorf("the session moved with %q, want the plan mode its host showed", argv)
	}
	if _, err := b.sessions.End(ctx, one.ID); err != nil {
		t.Fatal(err)
	}
	gone(t, ctx, one.ID, b.backend.Socket)
}
