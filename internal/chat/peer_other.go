//go:build !darwin

package chat

import (
	"errors"
	"net"
)

// PeerProgram is not known on systems Relay does not run on.
func PeerProgram(net.Conn) (string, error) {
	return "", errors.New("chat: the other program cannot be told on this system")
}

// PeerPID is not known on systems Relay does not run on.
func PeerPID(net.Conn) (int, error) {
	return 0, errors.New("chat: the other program cannot be told on this system")
}
