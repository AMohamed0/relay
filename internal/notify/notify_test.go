package notify

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// socket returns a short path, because a socket's path may be about 100 bytes.
func socket(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "rly")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "n.sock")
}

func TestNotesReachTheAppAndNobodyIsNoProblem(t *testing.T) {
	path := socket(t)
	// With no app running, sending is harmless and returns at once.
	begun := time.Now()
	Send(path, "session-1")
	if time.Since(begun) > time.Second {
		t.Error("sending with nobody listening took a long time")
	}

	// A socket left by an app that crashed does not stop the next one.
	left, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	left.Close()
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("the socket that was left behind: %v, %v", info, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	heard := make(chan string, 8)
	stopped := make(chan error, 1)
	go func() { stopped <- Listen(ctx, path, func(topic string) { heard <- topic }) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		// The socket that was left is open to more than its owner. The app's own is not.
		if info, err := os.Stat(path); err == nil && info.Mode()&os.ModeSocket != 0 && info.Mode().Perm() == 0o600 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the app never listened on a socket that only its owner may use")
		}
		time.Sleep(10 * time.Millisecond)
	}
	Send(path, "session-1")
	Send(path, "")
	Send(path, strings.Repeat("x", maxNote+1))
	Send(path, "session-2")
	for _, want := range []string{"session-1", "session-2"} {
		select {
		case got := <-heard:
			if got != want {
				t.Errorf("heard %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("never heard %q", want)
		}
	}
	cancel()
	if err := <-stopped; err == nil {
		t.Error("Listen returned no error after its context ended")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the socket was left behind: %v", err)
	}
}

// A socket left by an app that crashed is replaced. Anything else at that
// name is not Relay's, and is neither removed nor listened on.
func TestListenRemovesOnlyASocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "rly")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "n.sock")
	if err := os.WriteFile(path, []byte("somebody's notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := Listen(ctx, path, func(string) {}); err == nil {
		t.Error("a file in the socket's place was listened on")
	}
	if kept, err := os.ReadFile(path); err != nil || string(kept) != "somebody's notes" {
		t.Errorf("the file in the way is now %q, %v; want it left alone", kept, err)
	}
}
