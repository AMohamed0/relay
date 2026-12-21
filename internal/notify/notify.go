// Package notify lets the relay command tell the running app that it wrote
// something to the database, so the window can show it at once. Nothing
// depends on a note arriving: the database is the record, and the app reads
// it afresh whenever it opens.
package notify

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"time"
)

// maxNote is the longest note the app reads. Notes are session IDs and short words.
const maxNote = 512

// Inbox is the note that says the inbox or a delegated task changed. Every
// other note is the ID of a session that has something new.
const Inbox = "inbox"

// Usage is the note that says a provider's limits were stored. Every other
// note is the ID of a session, which is made of hex digits and so is never
// this word.
const Usage = "usage"
const Quota = "quota"
const Turn = "turn"

// Models is the note that says a provider's tool told of the models it offers.
const Models = "models"

// Send tells the app listening at path about topic. It never waits and never
// fails the caller: with no app running there is simply nobody to tell.
func Send(path, topic string) {
	if path == "" || topic == "" || len(topic) > maxNote {
		return
	}
	conn, err := net.DialTimeout("unixgram", path, 200*time.Millisecond)
	if err != nil {
		return
	}
	defer conn.Close()
	// A note that does not arrive is no loss: the window asks again by itself.
	_ = conn.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
	_, _ = conn.Write([]byte(topic))
}

// Listen calls heard for every note sent to path until the context ends. A
// socket left behind by an app that crashed is replaced.
func Listen(ctx context.Context, path string, heard func(topic string)) error {
	// Only a socket is cleared away. Anything else at that name is not Relay's to remove.
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("notify: %s is in the way and is not a socket", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("notify: clear %s: %w", path, err)
	}
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		return fmt.Errorf("notify: listen: %w", err)
	}
	// Only this person's programs may send notes.
	if err := os.Chmod(path, 0o600); err != nil {
		conn.Close()
		return fmt.Errorf("notify: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	defer os.Remove(path)
	buffer := make([]byte, maxNote)
	for {
		n, _, err := conn.ReadFromUnix(buffer)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("notify: %w", err)
		}
		if n > 0 {
			heard(string(buffer[:n]))
		}
	}
}
