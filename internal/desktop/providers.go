package desktop

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/providers/antigravity"
	"github.com/AMohamed0/relay/internal/providers/claude"
	"github.com/AMohamed0/relay/internal/providers/codex"
)

// Provider is one coding tool Relay can start, as the New session form shows it.
type Provider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Installed says whether its program was found on this Mac.
	Installed bool `json:"installed"`
	// Modes are how much it may do without asking, in the words of its own
	// terminal. A mode in which it asks for nothing is marked open and
	// carries the provider's own warning, which the window shows before the
	// person can pick it.
	Modes []chat.Mode `json:"modes"`
	// Models are the models the provider's own tool last said it offers, in
	// its order and its words. The window adds a "Default" entry of its own:
	// an empty model is the provider's default.
	Models []ModelOption `json:"models"`
	// DefaultModel is the tool's name for the model it starts with when
	// given none, such as "Opus 5.5". Empty when it did not say.
	DefaultModel string `json:"defaultModel"`
	// Efforts are the thinking levels the provider can start at while the
	// model is left to it, mildest first.
	Efforts []string `json:"efforts"`
	// Hooked means an entry an earlier Relay wrote is still in the person's
	// own hooks file for the provider. Relay no longer needs it, and the
	// window offers to take it out. Only Antigravity ever had one.
	Hooked bool `json:"hooked"`
}

// ModelOption is one model of a provider, by the provider's own ID for it.
type ModelOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Exact is the full model ID, such as claude-fable-5-2.
	Exact string `json:"exact"`
	// Older marks a version the tool lists apart from its current ones.
	Older bool `json:"older"`
	// Efforts are the thinking levels this model can run at, mildest first.
	// They are the provider's own where the tool did not say, and empty where it
	// said there are none. The window reads nil as empty, so nil is never sent.
	Efforts []string `json:"efforts"`
}

// Providers lists the tools Relay knows how to start.
type Providers struct {
	Backend *Backend
}

// catalogue pairs each provider with its program and the modes Relay offers.
// The mode IDs are the ones each provider's launch accepts.
var catalogue = []struct {
	Provider
	program string
}{
	{Provider{ID: claude.Provider, Name: "Claude Code", Modes: claude.LaunchModes(), Efforts: claude.Efforts()}, "claude"},
	{Provider{ID: codex.Provider, Name: "Codex", Modes: codex.LaunchModes(), Efforts: codex.Efforts()}, "codex"},
	{Provider{ID: antigravity.Provider, Name: "Antigravity", Modes: antigravity.LaunchModes(), Efforts: antigravity.Efforts()}, "agy"},
}

// modelsOf lists the models a provider's tool last said it offers, with the
// name of the one it starts by default. A tool not asked yet offers none.
// The levels are those the default model has, or those that suit any model
// where the tool does not say which it starts. efforts stand in for a model
// the tool named no levels for.
func (b *Backend) modelsOf(ctx context.Context, provider string, efforts []string) ([]ModelOption, string, []string) {
	out := []ModelOption{}
	list, found, err := b.Store.Models(ctx, provider)
	if err != nil || !found {
		return out, "", efforts
	}
	listed := list.Models
	if provider == antigravity.Provider {
		listed = antigravity.Offered(listed)
	}
	for _, m := range listed {
		levels := m.Levels
		if levels == nil {
			levels = efforts
		}
		out = append(out, ModelOption{ID: m.ID, Name: m.Label, Exact: m.Exact, Older: m.Older, Efforts: levels})
	}
	if m, ok := models.Find(list.Models, list.Default); ok {
		if m.Levels != nil {
			efforts = m.Levels
		}
		return out, m.Label, efforts
	}
	var shared []string
	for _, m := range out {
		switch {
		case len(m.Efforts) == 0:
		case shared == nil:
			shared = slices.Clone(m.Efforts)
		default:
			shared = slices.DeleteFunc(shared, func(level string) bool { return !slices.Contains(m.Efforts, level) })
		}
	}
	if shared != nil {
		efforts = shared
	}
	return out, "", efforts
}

// List returns every provider and whether it is installed.
func (p *Providers) List(ctx context.Context) []Provider {
	out := make([]Provider, 0, len(catalogue))
	for _, entry := range catalogue {
		one := entry.Provider
		one.Models, one.DefaultModel, one.Efforts = p.Backend.modelsOf(ctx, one.ID, one.Efforts)
		_, err := p.Backend.Launcher.Executable(entry.program)
		one.Installed = err == nil
		if one.ID == antigravity.Provider {
			// A hooks file that cannot be read is left alone, with nothing offered.
			hooked, err := antigravity.Installed(p.antigravityHooks())
			one.Hooked = err == nil && hooked
		}
		out = append(out, one)
	}
	return out
}

// antigravityHooks is the person's own Antigravity hooks file. An earlier
// Relay put an entry there that told it what Antigravity sessions did.
func (p *Providers) antigravityHooks() string {
	return filepath.Join(p.Backend.Home, ".gemini", "config", "hooks.json")
}

// DisconnectAntigravity removes the entry an earlier Relay left in the
// person's Antigravity hooks file and leaves their other hooks as they are.
// The window calls it only when the person asks.
func (p *Providers) DisconnectAntigravity(ctx context.Context) ([]Provider, error) {
	if err := antigravity.Remove(p.antigravityHooks()); err != nil {
		return nil, err
	}
	return p.List(ctx), nil
}
