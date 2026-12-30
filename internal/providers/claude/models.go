package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/models"
)

// Models asks Claude Code which models it offers. It starts Claude Code
// without its screen in an empty folder of its own, asks only the opening
// question every client asks (initialize) and leaves. No prompt is sent, so
// none of the allowance is used, and nothing is saved as a conversation.
// The person's hooks are switched off and no MCP server is started for it:
// nothing of theirs runs for a question about models. executable is the
// absolute path to claude.
//
// The answer was verified against Claude Code 2.1.353.
func Models(ctx context.Context, executable string) (models.List, error) {
	if !filepath.IsAbs(executable) {
		return models.List{}, errors.New("claude: models needs an absolute executable path")
	}
	empty, err := os.MkdirTemp("", "relay-models-")
	if err != nil {
		return models.List{}, fmt.Errorf("claude: models: %w", err)
	}
	defer os.RemoveAll(empty)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(ctx, executable, "--print", "--verbose",
		"--input-format", "stream-json", "--output-format", "stream-json",
		"--no-session-persistence", "--strict-mcp-config",
		"--settings", `{"disableAllHooks":true}`)
	cmd.Dir = empty
	input, err := cmd.StdinPipe()
	if err != nil {
		return models.List{}, fmt.Errorf("claude: models: %w", err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		return models.List{}, fmt.Errorf("claude: models: %w", err)
	}
	// Claude Code leaves by itself once its input closes, and is only
	// killed when it has not done so two seconds later.
	cmd.Cancel = input.Close
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return models.List{}, fmt.Errorf("claude: models: %w", err)
	}
	list, err := askModels(input, output)
	ended := ctx.Err()
	stop()
	// It was told to stop, so how it ended says nothing.
	_ = cmd.Wait()
	if err != nil {
		return models.List{}, fmt.Errorf("claude: models: %w", errors.Join(ended, err))
	}
	return list, nil
}

// modelsRequest names the one question Models asks.
const modelsRequest = "relay-models"

// askModels sends initialize and reads Claude Code's answer to it.
func askModels(input interface {
	Write([]byte) (int, error)
	Close() error
}, output interface{ Read([]byte) (int, error) }) (models.List, error) {
	defer input.Close()
	request := map[string]any{"type": "control_request", "request_id": modelsRequest, "request": map[string]string{"subtype": "initialize"}}
	if err := json.NewEncoder(input).Encode(request); err != nil {
		return models.List{}, err
	}
	lines := bufio.NewScanner(output)
	lines.Buffer(nil, 8<<20)
	for lines.Scan() {
		var message struct {
			Type     string
			Response struct {
				ID       string `json:"request_id"`
				Subtype  string
				Error    string
				Response struct {
					Models  []commandModel
					Version string `json:"claude_code_version"`
				}
			}
		}
		if json.Unmarshal(lines.Bytes(), &message) != nil || message.Type != "control_response" || message.Response.ID != modelsRequest {
			continue
		}
		if message.Response.Subtype != "success" {
			return models.List{}, fmt.Errorf("initialize was refused: %s", message.Response.Error)
		}
		list := modelList(message.Response.Response.Models, message.Response.Response.Version, time.Now())
		if len(list.Models) == 0 {
			return models.List{}, errors.New("initialize listed no models")
		}
		return list, nil
	}
	return models.List{}, errors.Join(errors.New("initialize was not answered"), lines.Err())
}

// answeredBy notes in the conversation when a reply comes from another
// model than the one before it, as when Claude Code falls back to another
// model partway through a session. The first reply sets the model and is
// not noted: the box's status line already names it.
func (c *Chat) answeredBy(m message) {
	if m.Parent != "" || m.Sidechain || m.IsReplay || m.Synthetic {
		return
	}
	var reply struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(m.Message, &reply) != nil || reply.Model == "" || reply.Model == "<synthetic>" {
		return
	}
	c.mu.Lock()
	before := c.answering
	c.answering = reply.Model
	label := c.settings.label(reply.Model)
	c.mu.Unlock()
	if before == "" || before == reply.Model {
		return
	}
	c.to.Put(chat.Item{ID: "model:" + m.UUID, Kind: chat.KindNotice, Text: "Answered by " + label, Done: true})
}

// levelsOf are the thinking levels Claude Code says a model can run at.
func levelsOf(m commandModel) []string {
	levels := []string{}
	for _, name := range m.SupportedEffortLevels {
		if models.IsLevel(name) {
			levels = append(levels, name)
		}
	}
	return levels
}

// modelList turns the models Claude Code lists in its answer to initialize
// into Relay's list. Its "default" entry is not a model of its own: it says
// which model Claude Code starts with when given none. Every other entry is
// started by its exact ID, so that a version never changes under the
// person: "fable" would move to the next Fable when one comes out.
func modelList(listed []commandModel, version string, read time.Time) models.List {
	list := models.List{Provider: Provider, Version: version, Read: read}
	seen := map[string]bool{}
	// A model listed without levels has none, once any is listed with some.
	levelled := slices.ContainsFunc(listed, func(m commandModel) bool { return len(m.SupportedEffortLevels) > 0 })
	for _, m := range listed {
		if m.Value == "" {
			continue
		}
		if m.Value == "default" {
			list.Default = m.ResolvedModel
			continue
		}
		id := m.ResolvedModel
		if id == "" {
			id = m.Value
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		label := m.DisplayName
		if label == "" {
			label = id
		}
		one := models.Model{ID: id, Label: label, Exact: id, Description: m.Description, Older: m.Overflow, ThinkingOff: m.SupportsThinkingOff}
		if levelled {
			one.Levels = levelsOf(m)
		}
		list.Models = append(list.Models, one)
	}
	return list
}
