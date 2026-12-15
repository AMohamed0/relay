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
