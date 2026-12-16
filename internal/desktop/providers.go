package desktop

import (
	"github.com/AMohamed0/relay/internal/chat"
	"path/filepath"

	"github.com/AMohamed0/relay/internal/autopilot"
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
	// Models are the models Relay names for the provider. The window adds a
	// "Default" entry of its own: an empty model is the provider's default.
	Models []ModelOption `json:"models"`
	// Efforts are the thinking levels the provider can start at, mildest first.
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
	{Provider{ID: claude.Provider, Name: "Claude Code", Modes: claude.LaunchModes(), Models: modelsOf(claude.Provider), Efforts: claude.Efforts()}, "claude"},
	{Provider{ID: codex.Provider, Name: "Codex", Modes: codex.LaunchModes(), Models: modelsOf(codex.Provider), Efforts: codex.Efforts()}, "codex"},
	{Provider{ID: antigravity.Provider, Name: "Antigravity", Modes: antigravity.LaunchModes(), Models: modelsOf(antigravity.Provider), Efforts: antigravity.Efforts()}, "agy"},
}

// modelsOf lists the models the routing names for a provider, in the order
// the roles of work first name them. Every model in the catalogue is routed
// for some kind of work.
func modelsOf(provider string) []ModelOption {
	var out []ModelOption
	seen := map[string]bool{}
	for _, role := range []autopilot.Role{autopilot.Plan, autopilot.Hard, autopilot.Feature, autopilot.Quick, autopilot.Review} {
		for _, m := range autopilot.Route(role) {
			if m.Provider == provider && !seen[m.ID] {
				seen[m.ID] = true
				out = append(out, ModelOption{ID: m.ID, Name: m.Name})
			}
		}
	}
	return out
}

// List returns every provider and whether it is installed.
func (p *Providers) List() []Provider {
	out := make([]Provider, 0, len(catalogue))
	for _, entry := range catalogue {
		one := entry.Provider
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
func (p *Providers) DisconnectAntigravity() ([]Provider, error) {
	if err := antigravity.Remove(p.antigravityHooks()); err != nil {
		return nil, err
	}
	return p.List(), nil
}
