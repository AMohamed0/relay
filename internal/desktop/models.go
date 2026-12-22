package desktop

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/providers/antigravity"
	"github.com/AMohamed0/relay/internal/providers/claude"
	"github.com/AMohamed0/relay/internal/providers/codex"
)

// ModelReader asks a provider's own tool which models it offers, without a
// prompt. executable is the absolute path to that tool.
type ModelReader func(ctx context.Context, executable string) (models.List, error)

// ModelReaders are the providers' own ways of listing their models.
var ModelReaders = map[string]ModelReader{claude.Provider: claude.Models, codex.Provider: codex.Models, antigravity.Provider: antigravity.Models}

// modelsEvery is how often the tools are asked again while the app is open.
// Each session a tool starts also says what it offers, so this only covers a
// tool nobody has used for a while.
const modelsEvery = 6 * time.Hour

// RefreshModels asks each installed provider's tool which models it offers,
// keeps what it says and tells the window. A tool that cannot be asked keeps
// the list it gave before, and does not hold up the others.
func RefreshModels(ctx context.Context, b *Backend, readers map[string]ModelReader) error {
	return refreshModels(ctx, b, readers, nil)
}

// refreshModels is RefreshModels for the providers in only, or for every
// provider when only is nil.
func refreshModels(ctx context.Context, b *Backend, readers map[string]ModelReader, only map[string]bool) error {
	var problems []error
	for _, entry := range catalogue {
		read, ok := readers[entry.ID]
		if !ok || (only != nil && !only[entry.ID]) {
			continue
		}
		executable, err := b.Launcher.Executable(entry.program)
		if err != nil {
			continue
		}
		asking, cancel := context.WithTimeout(ctx, readWait)
		list, err := read(asking, executable)
		cancel()
		if err == nil {
			list.Provider = entry.ID
			err = b.Store.SetModels(ctx, list)
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("desktop: ask %s for its models: %w", entry.Name, err))
		}
	}
	TellProviders(ctx, b)
	return errors.Join(problems...)
}

// TellProviders sends the window every provider as it stands now, with the
// models its tool last said it offers. The app calls it when a session's
// host stored a list.
func TellProviders(ctx context.Context, b *Backend) {
	if b.Emit != nil {
		b.Emit(ProvidersChanged, (&Providers{Backend: b}).List(ctx))
	}
}

// WatchModels asks the tools for their models when it starts and every six
// hours after, until the context ends. failed hears of each thing that went
// wrong, and the watch carries on.
//
// It is a function and not a method so that the window cannot call it.
func WatchModels(ctx context.Context, b *Backend, readers map[string]ModelReader, failed func(error)) {
	report := func(err error) {
		if err != nil && ctx.Err() == nil {
			failed(err)
		}
	}
	again := time.NewTicker(modelsEvery)
	defer again.Stop()
	report(RefreshModels(ctx, b, readers))
	for {
		select {
		case <-ctx.Done():
			return
		case <-again.C:
			report(RefreshModels(ctx, b, readers))
		}
	}
}
