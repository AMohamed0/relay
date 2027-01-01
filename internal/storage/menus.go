package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
)

// SetMenu keeps what a provider's own program lists when "/" is typed, in
// place of what it listed before.
func (s *Store) SetMenu(ctx context.Context, menu chat.Menu) error {
	if menu.Provider == "" || len(menu.Commands) == 0 && menu.Problem == "" {
		return nil
	}
	if menu.Read.IsZero() {
		menu.Read = time.Now()
	}
	data, err := json.Marshal(menu)
	if err != nil {
		return fmt.Errorf("storage: set menu: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO provider_menus (provider, menu, read_ms) VALUES (?, ?, ?)
		ON CONFLICT (provider) DO UPDATE SET menu = excluded.menu, read_ms = excluded.read_ms
		WHERE excluded.read_ms >= provider_menus.read_ms`, menu.Provider, string(data), menu.Read.UnixMilli()); err != nil {
		return fmt.Errorf("storage: set menu: %w", err)
	}
	return nil
}

// Menu returns what a provider's own program last listed. It is empty when
// it has not been read yet.
func (s *Store) Menu(ctx context.Context, provider string) (chat.Menu, error) {
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT menu FROM provider_menus WHERE provider = ?`, provider).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return chat.Menu{Provider: provider}, nil
	}
	menu := chat.Menu{}
	if err == nil {
		err = json.Unmarshal([]byte(data), &menu)
	}
	if err != nil {
		return chat.Menu{}, fmt.Errorf("storage: menu of %s: %w", provider, err)
	}
	return menu, nil
}
