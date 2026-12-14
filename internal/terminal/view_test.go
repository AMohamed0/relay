package terminal_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	. "github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
)

// readUntil collects what a view paints until it has shown want.
func readUntil(t *testing.T, v *View, want string) string {
	t.Helper()
	var seen bytes.Buffer
	found := make(chan error, 1)
	go func() {
		for !strings.Contains(seen.String(), want) {
			chunk, err := v.Next()
			if err != nil {
				found <- err
				return
			}
			seen.Write(chunk)
		}
		found <- nil
	}()
	select {
	case err := <-found:
		if err != nil {
			t.Fatalf("the view failed before showing %q: %v\nshown: %q", want, err, seen.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("the view never showed %q", want)
	}
	return seen.String()
}

func TestViewShowsTypesAndDetaches(t *testing.T) {
	core := coretest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	client := core.Dial(ctx, t)
	defer client.Close()
	// The program prints its screen size on request, and says so when it ends.
	const program = `echo ready; while read line; do case "$line" in size) stty size;; bye) exit 3;; *) echo "heard $line";; esac; done`
	session, err := client.Run(ctx, RunParams{Argv: []string{"/bin/sh", "-c", program}, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	view, err := Attach(ctx, core.Socket, session.Address, ViewOptions{Cols: 90, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	if view.Terminal.Address != session.Address || view.Terminal.PID != session.PID {
		t.Errorf("the view opened on %+v, want %s", view.Terminal, session.Address)
	}
	// The first paint holds what the program printed before anyone looked.
	readUntil(t, view, "ready")
	if err := view.Type([]byte("hello view\r")); err != nil {
		t.Fatal(err)
	}
	readUntil(t, view, "heard hello view")
	if err := view.Type([]byte("size\r")); err != nil {
		t.Fatal(err)
	}
	readUntil(t, view, "30 90")
	if err := view.Resize(100, 40); err != nil {
		t.Fatal(err)
	}
	if err := view.Type([]byte("size\r")); err != nil {
		t.Fatal(err)
	}
	readUntil(t, view, "40 100")

	// Closing the view detaches. The program is still there for the next one.
	if err := view.Close(); err != nil {
		t.Fatal(err)
	}
	if still, err := client.Get(ctx, session.Address); err != nil || !still.Live() || still.PID != session.PID {
		t.Fatalf("after detaching: %+v, %v; want the same live program", still, err)
	}
	again, err := Attach(ctx, core.Socket, session.Address, ViewOptions{Cols: 100, Rows: 40})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	readUntil(t, again, "heard hello view")

	// When the program ends, the view ends, and the record says why.
	if err := again.Type([]byte("bye\r")); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() {
		for {
			if _, err := again.Next(); err != nil {
				ended <- err
				return
			}
		}
	}()
	select {
	case err := <-ended:
		if !errors.Is(err, ErrViewEnded) {
			t.Errorf("the view ended with %v, want ErrViewEnded", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the view stayed open after its program ended")
	}
	if done, err := client.Get(ctx, session.Address); err != nil || done.Live() || done.ExitCode == nil || *done.ExitCode != 3 {
		t.Errorf("after the program ended: %+v, %v; want exit code 3", done, err)
	}
}

func TestObserverCannotType(t *testing.T) {
	core := coretest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	client := core.Dial(ctx, t)
	defer client.Close()
	session, err := client.Run(ctx, RunParams{Argv: []string{"/bin/sh", "-c", `echo ready; while read line; do echo "heard $line"; done`}, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	watcher, err := Attach(ctx, core.Socket, session.Address, ViewOptions{Cols: 80, Rows: 24, Observe: true})
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	readUntil(t, watcher, "ready")
	watcher.Type([]byte("from the observer\r"))
	// What a real viewer types still arrives, and the observer's line never does.
	typist, err := Attach(ctx, core.Socket, session.Address, ViewOptions{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	defer typist.Close()
	if err := typist.Type([]byte("from the typist\r")); err != nil {
		t.Fatal(err)
	}
	if shown := readUntil(t, watcher, "heard from the typist"); strings.Contains(shown, "observer") {
		t.Errorf("an observer's typing reached the program: %q", shown)
	}

	if _, err := Attach(ctx, core.Socket, "t999", ViewOptions{Cols: 80, Rows: 24}); !IsKind(err, KindNotFound) {
		t.Errorf("attaching to no terminal: %v, want not found", err)
	}
	if _, err := Attach(ctx, core.Socket, session.Address, ViewOptions{}); err == nil {
		t.Error("a view without a size was accepted")
	}
}
