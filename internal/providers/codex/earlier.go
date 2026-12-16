package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// Earlier lists the threads Codex keeps for a folder, newest first, at most
// limit of them: the ones its own /resume lists. Codex is asked for them
// through its app server, which starts no thread for the question. A
// thread is named by the name it was given, or else by how it began.
//
// thread/list and its answer were verified against Codex CLI 0.177.4.
func Earlier(ctx context.Context, executable, dir string, limit int) ([]chat.Earlier, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("codex: earlier threads need an absolute folder")
	}
	result, err := query(ctx, executable, func(input io.Writer, output io.Reader) (json.RawMessage, error) {
		return asked(input, output, map[string]bool{"experimentalApi": true}, "thread/list", map[string]any{"cwd": dir, "limit": limit, "sortKey": "updated_at"})
	})
	if err != nil {
		return nil, fmt.Errorf("codex: earlier threads: %w", err)
	}
	return parseThreads(result, dir)
}

// parseThreads reads the answer to thread/list. Only the threads of the
// folder asked about are kept, whatever Codex answers.
func parseThreads(result json.RawMessage, dir string) ([]chat.Earlier, error) {
	var list struct {
		Data []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Preview string `json:"preview"`
			Cwd     string `json:"cwd"`
			Updated int64  `json:"updatedAt"`
		} `json:"data"`
	}
	if err := json.Unmarshal(result, &list); err != nil {
		return nil, fmt.Errorf("codex: earlier threads: %w", err)
	}
	var out []chat.Earlier
	for _, thread := range list.Data {
		title := chat.Brief(thread.Name)
		if title == "" {
			title = chat.Brief(thread.Preview)
		}
		if thread.Cwd != dir || title == "" || !events.SafeID(thread.ID) {
			continue
		}
		out = append(out, chat.Earlier{ID: thread.ID, Title: title, UpdatedMs: thread.Updated * 1000})
	}
	return out, nil
}
