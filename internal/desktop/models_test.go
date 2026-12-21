package desktop

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/models"
)

func TestRefreshModelsKeepsWhatEachToolSaysAndTellsTheWindow(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	asked := map[string]string{}
	readers := map[string]ModelReader{
		"claude": func(_ context.Context, executable string) (models.List, error) {
			asked["claude"] = executable
			return models.List{Models: []models.Model{{ID: "claude-fable-5-2", Label: "Fable 5.2", Exact: "claude-fable-5-2"}}}, nil
		},
		"codex": func(context.Context, string) (models.List, error) {
			return models.List{}, errors.New("codex could not be asked")
		},
	}
	if err := RefreshModels(ctx, b.backend, readers); err == nil {
		t.Error("a tool that could not be asked was not reported")
	}
	if asked["claude"] == "" {
		t.Fatal("Claude Code was not asked")
	}
	list, found, err := b.backend.Store.Models(ctx, "claude")
	if err != nil || !found || list.Provider != "claude" || list.Models[0].Label != "Fable 5.2" {
		t.Errorf("kept %+v, %v, %v", list, found, err)
	}
	if _, found, _ := b.backend.Store.Models(ctx, "codex"); found {
		t.Error("a tool that could not be asked has a list")
	}
	deadline := time.After(15 * time.Second)
	for {
		select {
		case e := <-b.window:
			if providers, ok := e.data.([]Provider); ok && e.event == ProvidersChanged {
				for _, p := range providers {
					if p.ID == "claude" && (len(p.Models) != 1 || p.Models[0].Name != "Fable 5.2") {
						t.Errorf("the window was told %+v", p)
					}
				}
				return
			}
		case <-deadline:
			t.Fatal("the window was never told the providers' models")
		}
	}
}
