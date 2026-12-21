package desktop

import (
	"context"
	"errors"
	"time"
)

// Pin pins a session to the top of its workspace's list, or unpins it.
func (s *Sessions) Pin(ctx context.Context, id string, pinned bool) (Session, error) {
	at := time.Time{}
	if pinned {
		at = time.Now()
	}
	if err := s.Backend.Store.PinSession(ctx, id, at); err != nil {
		return Session{}, err
	}
	return s.tell(ctx, id)
}

// Archive takes a session whose program is not running out of its
// workspace's list, or puts it back. Its conversation stays, and starting
// its program again puts it back too.
func (s *Sessions) Archive(ctx context.Context, id string, archived bool) (Session, error) {
	at := time.Time{}
	if archived {
		now, err := s.current(ctx, id)
		if err != nil {
			return Session{}, err
		}
		if now.Live {
			return Session{}, errors.New("Only a session that isn't running can be archived.")
		}
		at = time.Now()
	}
	if err := s.Backend.Store.ArchiveSession(ctx, id, at); err != nil {
		return Session{}, err
	}
	return s.tell(ctx, id)
}
