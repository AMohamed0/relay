package handoff

import (
	"context"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/storage"
)

// SnapshotLocal persists a deterministic local-metadata checkpoint for a session
// without calling any model or making any commits. If the latest checkpoint
// already matches branch, revision, files, conversation, pending action and
// side-effect flag, it returns the existing checkpoint without creating noise.
func (h *Handoffs) SnapshotLocal(ctx context.Context, session, pendingAction string) (storage.Checkpoint, error) {
	w, earlier, err := h.held(ctx, session)
	if err != nil {
		return storage.Checkpoint{}, err
	}
	objective, err := h.objective(ctx, w, earlier)
	if err != nil {
		return storage.Checkpoint{}, err
	}
	var last *storage.Checkpoint
	for i := range earlier {
		if !earlier[i].Assembled {
			last = &earlier[i]
		}
	}
	reader, folder, err := h.folder(ctx, w)
	if err != nil {
		return storage.Checkpoint{}, err
	}
	state, err := reader.Status(ctx, folder)
	if err != nil {
		return storage.Checkpoint{}, err
	}
	conversation, _ := h.Store.Conversation(ctx, session)
	recent, _ := h.Store.RecentSessionEvents(ctx, session, 25)
	inferredPending, uncertain := storage.InspectSideEffects(recent)
	if strings.TrimSpace(pendingAction) == "" {
		pendingAction = inferredPending
	}
	if len(earlier) > 0 {
		latest := earlier[len(earlier)-1]
		if latest.Session == session &&
			latest.Branch == state.Branch &&
			latest.Baseline == state.Revision &&
			slices.Equal(latest.Files, state.Files) &&
			latest.Conversation == conversation &&
			latest.PendingAction == pendingAction &&
			latest.UncertainSideEffects == uncertain {
			return latest, nil
		}
	}
	c := Assembled(objective, last, state)
	c.Session = session
	c.Conversation = conversation
	c.PendingAction = pendingAction
	c.UncertainSideEffects = uncertain
	c.Created = h.now()
	return h.Store.SaveCheckpoint(ctx, c)
}
