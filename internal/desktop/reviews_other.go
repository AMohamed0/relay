//go:build !darwin

package desktop

import (
	"context"
	"errors"
)

// sessionServing is not known on systems Relay does not run on.
func sessionServing(context.Context, int) (string, error) {
	return "", errors.New("the program listening there cannot be told on this system")
}
