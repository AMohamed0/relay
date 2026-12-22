package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/models"
)

// Models asks Codex which models it offers. Like Usage it starts Codex's own
// app server, asks and stops it. No thread is started and no prompt is sent.
// executable is the absolute path to codex.
//
// model/list and its answer were verified against Codex CLI 0.179.0.
func Models(ctx context.Context, executable string) (models.List, error) {
	var version string
	var listed []modelOption
	_, err := query(ctx, executable, func(input io.Writer, output io.Reader) (json.RawMessage, error) {
		hello, err := conversed(input, output, nil, func(ask func(string, any) (json.RawMessage, error)) error {
			var err error
			listed, err = allModels(ask)
			return err
		})
		version = agentVersion(hello)
		return nil, err
	})
	if err != nil {
		return models.List{}, fmt.Errorf("codex: models: %w", err)
	}
	list := modelList(listed, version, time.Now())
	if len(list.Models) == 0 {
		return models.List{}, errors.New("codex: models: model/list listed none")
	}
	return list, nil
}

// pagesMost bounds how many pages of models are read.
const pagesMost = 20

// allModels reads every page of model/list.
func allModels(ask func(string, any) (json.RawMessage, error)) ([]modelOption, error) {
	var all []modelOption
	cursor := ""
	for range pagesMost {
		params := map[string]string{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := ask("model/list", params)
		if err != nil {
			return nil, err
		}
		var page struct {
			Data       []modelOption
			NextCursor string
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Data...)
		if page.NextCursor == "" || page.NextCursor == cursor {
			break
		}
		cursor = page.NextCursor
	}
	return all, nil
}

// agentVersion reads Codex's version from its answer to initialize, whose
// user agent reads like "relay/0.179.0 (Mac OS 15.6.0; arm64) ...".
func agentVersion(hello json.RawMessage) string {
	var answer struct {
		UserAgent string `json:"userAgent"`
	}
	if json.Unmarshal(hello, &answer) != nil {
		return ""
	}
	return userAgentVersion(answer.UserAgent)
}

// userAgentVersion is the version in a Codex user agent.
func userAgentVersion(agent string) string {
	_, rest, ok := strings.Cut(agent, "/")
	if !ok {
		return ""
	}
	version, _, _ := strings.Cut(rest, " ")
	return version
}

// modelList turns the models Codex lists into Relay's list. Codex starts a
// model by its own ID, which names its version. A hidden model is one Codex
// keeps out of its own picker, and Relay does too.
func modelList(listed []modelOption, version string, read time.Time) models.List {
	list := models.List{Provider: Provider, Version: version, Read: read}
	seen := map[string]bool{}
	for _, m := range listed {
		if m.Model == "" || m.Hidden || seen[m.Model] {
			continue
		}
		seen[m.Model] = true
		if m.IsDefault {
			list.Default = m.Model
		}
		var levels []string
		for _, e := range m.SupportedReasoningEfforts {
			// Codex may list a level Relay does not start it at.
			if slices.Contains(efforts, e.ReasoningEffort) {
				levels = append(levels, e.ReasoningEffort)
			}
		}
		list.Models = append(list.Models, models.Model{ID: m.Model, Label: firstText(m.DisplayName, m.Model), Exact: m.Model, Description: m.Description, Levels: levels})
	}
	models.MarkOlder(list.Models)
	return list
}
