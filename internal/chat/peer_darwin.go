package chat

import (
	"bytes"
	"errors"
	"net"

	"golang.org/x/sys/unix"
)

// PeerProgram returns the program at the other end of a Unix socket
// connection, as the system knows it: the path of its executable.
func PeerProgram(conn net.Conn) (string, error) {
	local, ok := conn.(*net.UnixConn)
	if !ok {
		return "", errors.New("chat: not a local connection")
	}
	raw, err := local.SyscallConn()
	if err != nil {
		return "", err
	}
	pid, asked := 0, error(nil)
	if err := raw.Control(func(fd uintptr) {
		pid, asked = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	}); err != nil {
		return "", err
	}
	if asked != nil {
		return "", asked
	}
	// What a process was started with begins with a count, then the path of
	// its executable.
	started, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return "", err
	}
	if len(started) < 5 {
		return "", errors.New("chat: the system did not say what the other program is")
	}
	path, _, _ := bytes.Cut(started[4:], []byte{0})
	return string(path), nil
}
