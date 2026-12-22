package desktop

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestServesForASession is not a test: it is the program the next one starts.
func TestServesForASession(t *testing.T) {
	switch os.Getenv("RELAY_TEST_SERVES") {
	case "":
		return
	case "through":
		// A program of a session's that starts its server without naming the session.
		cmd := exec.Command(os.Args[0], "-test.run=^TestServesForASession$")
		cmd.Env = append(slices.DeleteFunc(os.Environ(), func(one string) bool { return strings.HasPrefix(one, "RELAY_") }), "RELAY_TEST_SERVES=1")
		cmd.Stdin, cmd.Stdout = os.Stdin, os.Stdout
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		return
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("port %d\n", listener.Addr().(*net.TCPAddr).Port)
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}

func TestAServersSessionIsReadFromTheProgramBehindIt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	without := slices.DeleteFunc(os.Environ(), func(one string) bool { return strings.HasPrefix(one, "RELAY_SESSION=") })
	serve := func(how string) int {
		t.Helper()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestServesForASession$")
		cmd.Env = append(slices.Clone(without), "RELAY_TEST_SERVES="+how, "RELAY_SESSION=abc123")
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			stdin.Close()
			_ = cmd.Wait()
		})
		for lines := bufio.NewScanner(stdout); lines.Scan(); {
			if port, ok := strings.CutPrefix(lines.Text(), "port "); ok {
				number, err := strconv.Atoi(port)
				if err != nil {
					t.Fatal(err)
				}
				return number
			}
		}
		t.Fatal("the program never listened")
		return 0
	}
	for _, how := range []string{"itself", "through"} {
		if found, err := sessionServing(ctx, serve(how)); err != nil || found != "abc123" {
			t.Errorf("served %s, the session is %q, %v", how, found, err)
		}
	}
	if found, err := sessionServing(ctx, 1); err == nil {
		t.Errorf("a port nobody listens on belongs to %q", found)
	}
}

func TestAnArgumentIsNotTakenForTheSession(t *testing.T) {
	started := func(env ...string) []byte {
		raw := binary.NativeEndian.AppendUint32(nil, 2)
		return append(raw, "/bin/serve\x00\x00\x00\x00serve\x00RELAY_SESSION=forged\x00"+strings.Join(env, "\x00")+"\x00\x00"...)
	}
	if found := toldSession(started("HOME=/Users/sam", "RELAY_SESSION=real")); found != "real" {
		t.Errorf("found %q", found)
	}
	if found := toldSession(started("HOME=/Users/sam")); found != "" {
		t.Errorf("an argument was taken for the session: %q", found)
	}
	if found := toldSession([]byte{255, 255, 255, 255}); found != "" {
		t.Errorf("found %q in nothing", found)
	}
}
