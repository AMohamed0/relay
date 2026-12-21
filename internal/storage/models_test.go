package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/models"
)

func TestModelsKeepTheNewestListTheToolGave(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	if _, found, err := s.Models(ctx, "claude"); err != nil || found {
		t.Fatalf("before any list: found %v, %v", found, err)
	}
	now := time.UnixMilli(1_797_165_000_000)
	newer := models.List{Provider: "claude", Version: "2.1.353", Default: "claude-opus-5-5", Read: now,
		Models: []models.Model{{ID: "claude-fable-5-2", Label: "Fable 5.2", Exact: "claude-fable-5-2"}}}
	if err := s.SetModels(ctx, newer); err != nil {
		t.Fatal(err)
	}
	older := models.List{Provider: "claude", Read: now.Add(-time.Hour), Models: []models.Model{{ID: "claude-fable-5-1", Label: "Fable 5.1"}}}
	if err := s.SetModels(ctx, older); err != nil {
		t.Fatal(err)
	}
	if err := s.SetModels(ctx, models.List{Provider: "claude", Read: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	got, found, err := s.Models(ctx, "claude")
	if err != nil || !found {
		t.Fatalf("found %v, %v", found, err)
	}
	if len(got.Models) != 1 || got.Models[0].Label != "Fable 5.2" || got.Version != "2.1.353" || got.Default != "claude-opus-5-5" || !got.Read.Equal(now) {
		t.Errorf("kept %+v, want the newest list with models in it", got)
	}
}
