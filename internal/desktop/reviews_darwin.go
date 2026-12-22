package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// sessionServing names the session whose program listens on a port of this
// Mac. When several programs do, on different addresses, all must be the
// same session's.
func sessionServing(ctx context.Context, port int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-Fp").Output()
	if err != nil {
		return "", errors.New("nothing listens there")
	}
	owner := ""
	for line := range strings.Lines(string(out)) {
		pid, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(line), "p"))
		if !strings.HasPrefix(line, "p") || err != nil {
			continue
		}
		session, err := sessionAmong(pid, startedWith)
		if err != nil {
			return "", err
		}
		if owner != "" && session != owner {
			return "", errors.New("several programs listen there")
		}
		owner = session
	}
	return owner, nil
}

// startedWith reads the session a program was told it belongs to, and the
// program that started it.
func startedWith(pid int) (string, int, error) {
	about, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return "", 0, err
	}
	parent := int(about.Eproc.Ppid)
	// Another account's program cannot be read, and is nobody's session.
	raw, _ := unix.SysctlRaw("kern.procargs2", pid)
	if len(raw) < 4 {
		return "", parent, nil
	}
	return toldSession(raw), parent, nil
}

// toldSession finds RELAY_SESSION in what the system keeps of a program's
// start: a count of arguments, the program's path, padding, the arguments
// and then the environment. An argument is never taken for it.
func toldSession(raw []byte) string {
	args := int(binary.NativeEndian.Uint32(raw))
	_, rest, _ := bytes.Cut(raw[4:], []byte{0})
	words := bytes.Split(bytes.TrimLeft(rest, "\x00"), []byte{0})
	for _, word := range words[min(max(args, 0), len(words)):] {
		if session, ok := bytes.CutPrefix(word, []byte("RELAY_SESSION=")); ok {
			return string(session)
		}
	}
	return ""
}
