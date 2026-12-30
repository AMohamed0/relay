package antigravity

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/models"
)

// Models asks the Antigravity CLI which models it offers. "agy models" only
// lists them: it starts no conversation and uses none of the allowance.
// executable is the absolute path to agy.
//
// Its output was verified against Antigravity CLI 1.6.1: one model a line,
// its ID and name apart by a tab.
func Models(ctx context.Context, executable string) (models.List, error) {
	if !filepath.IsAbs(executable) {
		return models.List{}, errors.New("antigravity: models needs an absolute executable path")
	}
	output, err := exec.CommandContext(ctx, executable, "models").Output()
	if err != nil {
		return models.List{}, fmt.Errorf("antigravity: models: %w", err)
	}
	list := ParseModels(output, time.Now())
	if len(list.Models) == 0 {
		return models.List{}, errors.New("antigravity: models: agy listed none")
	}
	return list, nil
}

// ParseModels reads the output of "agy models". A line without a tab is not
// a model.
func ParseModels(output []byte, read time.Time) models.List {
	list := models.List{Provider: Provider, Read: read}
	lines := bufio.NewScanner(bytes.NewReader(output))
	for lines.Scan() {
		id, name, ok := strings.Cut(lines.Text(), "\t")
		id, name = strings.TrimSpace(id), strings.TrimSpace(name)
		if !ok || id == "" || strings.ContainsAny(id, " ") {
			continue
		}
		list.Models = append(list.Models, model(id, name))
	}
	models.MarkOlder(list.Models)
	return list
}

// Split parts a model ID that names its thinking level, such as
// gemini-4-neon-high, into the model and the level. agy takes the model by
// itself too, and the level apart from it. An ID without a level is returned
// as it is.
func Split(id string) (model, level string) {
	for _, level := range efforts {
		if model, ok := strings.CutSuffix(id, "-"+level); ok && model != "" {
			return model, level
		}
	}
	return id, ""
}

// levelOf is Split for a model with its name, which says the level too, as in
// "Gemini Neon (High)". It finds a level that is not known here where the same
// model has one that is: "Orchestrator (Neon)" is no level of an Orchestrator.
func levelOf(m models.Model, listed []models.Model) (id, level string) {
	if id, level = Split(m.ID); level != "" {
		return id, level
	}
	_, said, _ := strings.Cut(m.Label, " (")
	level = strings.ToLower(strings.TrimSuffix(said, ")"))
	id, ok := strings.CutSuffix(m.ID, "-"+level)
	if ok && models.IsLevel(level) && slices.ContainsFunc(listed, func(other models.Model) bool {
		same, known := Split(other.ID)
		return same == id && known != ""
	}) {
		return id, level
	}
	return m.ID, ""
}

// Offered folds agy's list, which has an entry for each level of a model,
// into one entry for each model with the levels it can run at.
func Offered(listed []models.Model) []models.Model {
	var out []models.Model
	at := map[string]int{}
	for _, m := range listed {
		id, level := levelOf(m, listed)
		i, ok := at[id]
		if !ok {
			label := m.Label
			// The name says the level too: "Gemini Neon (High)".
			if name, said, ok := strings.Cut(label, " ("); ok && strings.EqualFold(said, level+")") {
				label = name
			}
			i, at[id] = len(out), len(out)
			out = append(out, models.Model{ID: id, Label: label, Exact: id, Description: m.Description, Levels: []string{}})
		}
		if level != "" {
			out[i].Levels = append(out[i].Levels, level)
		}
	}
	for _, m := range out {
		// One that is not known here comes after those that are.
		place := func(level string) int {
			if i := slices.Index(efforts, level); i >= 0 {
				return i
			}
			return len(efforts)
		}
		slices.SortStableFunc(m.Levels, func(a, b string) int { return place(a) - place(b) })
	}
	models.MarkOlder(out)
	return out
}

// model is one of agy's models by its ID and its own name for it.
func model(id, name string) models.Model {
	if name == "" {
		name = id
	}
	return models.Model{ID: id, Label: name, Exact: id}
}
