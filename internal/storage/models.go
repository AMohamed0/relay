package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/AMohamed0/relay/internal/models"
)

// SetModels keeps what a provider's tool said it offers, in place of what it
// said before. An empty list is not kept: a tool that answered with nothing
// has not taken its models away.
func (s *Store) SetModels(ctx context.Context, list models.List) error {
	if list.Provider == "" || len(list.Models) == 0 {
		return nil
	}
	if list.Read.IsZero() {
		list.Read = time.Now()
	}
	data, err := json.Marshal(list)
	if err != nil {
		return fmt.Errorf("storage: set models: %w", err)
	}
	// A list read before the one kept is older news, whichever process
	// stores it last.
	_, err = s.db.ExecContext(ctx, `INSERT INTO provider_models (provider, list, read_ms) VALUES (?, ?, ?)
		ON CONFLICT (provider) DO UPDATE SET list = excluded.list, read_ms = excluded.read_ms
		WHERE excluded.read_ms >= provider_models.read_ms`, list.Provider, string(data), list.Read.UnixMilli())
	if err != nil {
		return fmt.Errorf("storage: set models: %w", err)
	}
	return nil
}

// Models returns what a provider's tool last said it offers. found is false
// when it has not said yet.
func (s *Store) Models(ctx context.Context, provider string) (list models.List, found bool, err error) {
	var data string
	err = s.db.QueryRowContext(ctx, `SELECT list FROM provider_models WHERE provider = ?`, provider).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return models.List{Provider: provider}, false, nil
	}
	if err != nil {
		return models.List{}, false, fmt.Errorf("storage: models: %w", err)
	}
	if err := json.Unmarshal([]byte(data), &list); err != nil {
		return models.List{}, false, fmt.Errorf("storage: models of %s: %w", provider, err)
	}
	return list, true, nil
}
