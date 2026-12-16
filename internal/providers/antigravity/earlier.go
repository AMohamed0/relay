package antigravity

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// Earlier lists the conversations agy keeps for a folder, newest first, at
// most limit of them: the ones its own /resume lists. agy is asked for them
// over the protocol Relay runs it with, and no conversation is opened for
// the question.
//
// session/list and its answer were verified against Antigravity CLI 1.5.31.
func Earlier(ctx context.Context, executable, dir string, limit int) ([]chat.Earlier, error) {
	if !filepath.IsAbs(executable) || !filepath.IsAbs(dir) {
		return nil, errors.New("antigravity: earlier conversations need an absolute executable and folder")
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	agy := exec.CommandContext(ctx, executable, "acp")
	input, err := agy.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("antigravity: earlier conversations: %w", err)
	}
	output, err := agy.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("antigravity: earlier conversations: %w", err)
	}
	// agy leaves by itself once its input closes. It is only killed when it
	// has not done so two seconds later.
	agy.Cancel = input.Close
	agy.WaitDelay = 2 * time.Second
	if err := agy.Start(); err != nil {
		return nil, fmt.Errorf("antigravity: earlier conversations: %w", err)
	}
	lines := bufio.NewScanner(output)
	lines.Buffer(nil, 4<<20)
	ask := func(id int, method string, params any) (json.RawMessage, error) {
		if err := json.NewEncoder(input).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
			return nil, err
		}
		for lines.Scan() {
			var answer struct {
				ID     *int            `json:"id"`
				Method string          `json:"method"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Code int `json:"code"`
				} `json:"error"`
			}
			if json.Unmarshal(lines.Bytes(), &answer) != nil || answer.Method != "" || answer.ID == nil || *answer.ID != id {
				continue
			}
			if answer.Error != nil {
				return nil, fmt.Errorf("%s refused with code %d", method, answer.Error.Code)
			}
			return answer.Result, nil
		}
		return nil, errors.Join(fmt.Errorf("%s was not answered", method), lines.Err())
	}
	_, err = ask(1, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}, "clientInfo": map[string]string{"name": "relay", "title": "Relay", "version": "1"}})
	var result json.RawMessage
	if err == nil {
		result, err = ask(2, "session/list", map[string]string{"cwd": dir})
	}
	ended := ctx.Err()
	stop()
	// It was told to stop, so how it ended says nothing.
	_ = agy.Wait()
	if err != nil {
		return nil, fmt.Errorf("antigravity: earlier conversations: %w", errors.Join(ended, err))
	}
	return parseSessions(result, dir, limit)
}

// parseSessions reads the answer to session/list. agy answers with the
// conversations of every folder, so only the folder asked about is kept.
func parseSessions(result json.RawMessage, dir string, limit int) ([]chat.Earlier, error) {
	var list struct {
		Sessions []struct {
			ID      string    `json:"sessionId"`
			Cwd     string    `json:"cwd"`
			Title   string    `json:"title"`
			Updated time.Time `json:"updatedAt"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(result, &list); err != nil {
		return nil, fmt.Errorf("antigravity: earlier conversations: %w", err)
	}
	var out []chat.Earlier
	for _, s := range list.Sessions {
		if title := chat.Brief(s.Title); s.Cwd == dir && title != "" && events.SafeID(s.ID) {
			out = append(out, chat.Earlier{ID: s.ID, Title: title, UpdatedMs: s.Updated.UnixMilli()})
		}
	}
	slices.SortStableFunc(out, func(a, b chat.Earlier) int { return int(b.UpdatedMs/1000 - a.UpdatedMs/1000) })
	return out[:min(len(out), limit)], nil
}
