package codex

import (
	"errors"
	"testing"

	"github.com/AMohamed0/relay/internal/events"
)

func TestLaunchNeedsASandboxRelayOffers(t *testing.T) {
	// Full access is a sandbox a launch may name. Who may ask for it is the
	// launcher's to decide: only a session the person picked it for.
	for _, sandbox := range []string{"read-only", "workspace-write", "danger-full-access"} {
		if err := (Launch{Executable: "/opt/homebrew/bin/codex", Sandbox: sandbox, Model: "gpt-6.2-sol"}).Check(); err != nil {
			t.Errorf("%s: %v", sandbox, err)
		}
	}
	for name, launch := range map[string]Launch{
		"bare command": {Executable: "codex", Sandbox: "read-only"},
		"unknown":      {Executable: "/opt/homebrew/bin/codex", Sandbox: "host"},
		"no sandbox":   {Executable: "/opt/homebrew/bin/codex"},
	} {
		if err := launch.Check(); err == nil {
			t.Errorf("%s: launch was accepted", name)
		}
	}
}

// A stored ID that reads as an option is never handed back to Codex as the
// session to carry on.
func TestLaunchRefusesASessionThatReadsAsAnOption(t *testing.T) {
	if err := (Launch{Executable: "/opt/homebrew/bin/codex", Sandbox: "read-only", Resume: "0199-abc"}).Check(); err != nil {
		t.Errorf("a plain session ID: %v", err)
	}
	for _, id := range []string{"--dangerously-bypass-approvals-and-sandbox", "-c", "--sandbox=danger-full-access", "a b"} {
		err := Launch{Executable: "/opt/homebrew/bin/codex", Sandbox: "read-only", Resume: id}.Check()
		if !errors.Is(err, events.ErrUnsafeID) {
			t.Errorf("resuming %q gave %v; want it refused", id, err)
		}
	}
}

func TestLaunchCanSetTheReasoningEffort(t *testing.T) {
	// Which efforts there are is Codex's to say, so a new one is taken too.
	for _, effort := range []string{"", "medium", "persistent", "some-later-one"} {
		if err := (Launch{Executable: "/opt/homebrew/bin/codex", Sandbox: "read-only", Effort: effort}).Check(); err != nil {
			t.Errorf("effort %q: %v", effort, err)
		}
	}
	for _, effort := range []string{"--config", "a b", "High", "x\ny"} {
		if err := (Launch{Executable: "/opt/homebrew/bin/codex", Sandbox: "read-only", Effort: effort}).Check(); err == nil {
			t.Errorf("%q was taken for an effort", effort)
		}
	}
}
