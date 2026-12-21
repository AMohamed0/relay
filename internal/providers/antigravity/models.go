package antigravity

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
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

// model is one of agy's models by its ID and its own name for it.
func model(id, name string) models.Model {
	if name == "" {
		name = id
	}
	return models.Model{ID: id, Label: name, Exact: id}
}
