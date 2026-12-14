package desktop

import (
	"path/filepath"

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
	// Modes are how much it may do without asking, in its own terms, mildest
	// first. Relay never lists a mode that removes the provider's own checks.
	Modes []Mode `json:"modes"`
	// Reports says whether the provider's hooks tell Relay what it does:
	// "ready", or "missing" when a hooks file of the person's needs Relay's
	// entry first. It is empty for providers that are told at launch.
	Reports string `json:"reports"`
	// HooksFile is the file Relay's entry goes in when Reports is "missing".
	HooksFile string `json:"hooksFile"`
}

// Mode is one of a provider's own permission settings.
type Mode struct {
	ID    string `json:"id"`
	Label string `json:"label"`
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
	{Provider{ID: claude.Provider, Name: "Claude Code", Modes: []Mode{
		{"manual", "Ask before edits"}, {"acceptEdits", "Accept edits"}, {"plan", "Plan only"}, {"auto", "Auto"},
	}}, "claude"},
	{Provider{ID: codex.Provider, Name: "Codex", Modes: []Mode{
		{"read-only", "Read only"}, {"workspace-write", "Write in workspace"},
	}}, "codex"},
	{Provider{ID: antigravity.Provider, Name: "Antigravity", Modes: []Mode{
		{"plan", "Plan only"}, {"accept-edits", "Accept edits"}, {"auto", "Auto"},
	}}, "agy"},
}

// List returns every provider and whether it is installed.
func (p *Providers) List() []Provider {
	out := make([]Provider, 0, len(catalogue))
	for _, entry := range catalogue {
		one := entry.Provider
		_, err := p.Backend.Launcher.Executable(entry.program)
		one.Installed = err == nil
		if one.ID == antigravity.Provider {
			one.Reports, one.HooksFile = "missing", p.antigravityHooks()
			if ready, err := antigravity.Installed(one.HooksFile, p.Backend.Launcher.Reporter); err == nil && ready {
				one.Reports = "ready"
			}
		}
		out = append(out, one)
	}
	return out
}

// antigravityHooks is the person's own Antigravity hooks file. Antigravity
// reads hooks from there and from each workspace, never from its settings.
func (p *Providers) antigravityHooks() string {
	return filepath.Join(p.Backend.Home, ".gemini", "config", "hooks.json")
}

// ConnectAntigravity adds Relay's entry to the person's Antigravity hooks
// file, so Antigravity sessions report what they do. The window calls it
// only when the person asks. Their other hooks are left as they are.
func (p *Providers) ConnectAntigravity() ([]Provider, error) {
	if err := antigravity.Install(p.antigravityHooks(), p.Backend.Launcher.Reporter); err != nil {
		return nil, err
	}
	return p.List(), nil
}
