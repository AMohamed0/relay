package chat

import (
	"bytes"
	"errors"
	"net"

	"golang.org/x/sys/unix"
)

// PeerPID returns the process at the other end of a Unix socket connection.
func PeerPID(conn net.Conn) (int, error) {
	local, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, errors.New("chat: not a local connection")
	}
	raw, err := local.SyscallConn()
	if err != nil {
		return 0, err
	}
	pid, asked := 0, error(nil)
	if err := raw.Control(func(fd uintptr) {
		pid, asked = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	}); err != nil {
		return 0, err
	}
	return pid, asked
}

// PeerProgram returns the program at the other end of a Unix socket
// connection, as the system knows it: the path of its executable.
func PeerProgram(conn net.Conn) (string, error) {
	pid, err := PeerPID(conn)
	if err != nil {
		return "", err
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
