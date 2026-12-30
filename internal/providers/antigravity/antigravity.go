// Package antigravity adapts the Antigravity CLI to Relay: how to start it
// without its screen, how to read the conversation it reports, and how to
// ask it what is left of the account's quota.
//
// An earlier Relay learned what an Antigravity session did from a hook: it
// put an entry of its own in the person's hooks file, which runs "relay hook
// antigravity" for every Antigravity session. Relay no longer needs the hook
// and no longer writes the entry. Reply, Installed and Remove are what is
// left of it: they answer an entry that is still in place, say whether one
// is, and take it out when the person asks.
package antigravity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/models"
)

// Provider is the name Relay stores for Antigravity.
const Provider = "antigravity"

// Reply is what "relay hook antigravity" prints: an empty answer, which
// leaves tool results, steps and the stop decision exactly as they were.
const Reply = "{}\n"

// entryName is the key of Relay's entry in an Antigravity hooks file.
const entryName = "relay"

// Installed reports whether the hooks file at path still holds the entry an
// earlier Relay wrote. A missing file holds none, and neither does a file
// whose entry of that name is somebody else's.
func Installed(path string) (bool, error) {
	file, err := readHooks(path)
	if err != nil {
		return false, err
	}
	have, ok := file[entryName]
	return ok && isRelays(have), nil
}

// Remove takes Relay's entry out of the hooks file at path and leaves every
// other entry as it was. An entry that Relay did not write is left alone, and
// so is a file without one. A missing file has nothing to remove.
func Remove(path string) error {
	path = resolveHooks(path)
	file, err := readHooks(path)
	if err != nil {
		return err
	}
	if have, ok := file[entryName]; !ok || !isRelays(have) {
		return nil
	}
	delete(file, entryName)
	return writeHooks(path, file)
}

// resolveHooks follows a hooks file that is a link, as a dotfiles folder makes
// them, so the file behind the link is the one that is rewritten.
func resolveHooks(path string) string {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		return target
	}
	return path
}

// isRelays reports whether a hooks entry is Relay's, by the reporter command
// it runs.
func isRelays(entry json.RawMessage) bool {
	return bytes.Contains(entry, []byte(" hook "+Provider))
}

// writeHooks replaces the hooks file at path with file.
func writeHooks(path string, file map[string]json.RawMessage) error {
	out, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("antigravity: %w", err)
	}
	// The file keeps who may read it. Should it have gone meanwhile, the new
	// one is the person's alone.
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	// Written beside the file and moved over it, so Antigravity never reads
	// half of one. The name is new each time and the file must not exist yet,
	// so nothing put there beforehand is written through.
	temporary, err := os.CreateTemp(filepath.Dir(path), ".relay-hooks-*")
	if err != nil {
		return fmt.Errorf("antigravity: %w", err)
	}
	defer os.Remove(temporary.Name())
	_, err = temporary.Write(append(out, '\n'))
	if err = errors.Join(err, temporary.Chmod(mode), temporary.Close()); err != nil {
		return fmt.Errorf("antigravity: %w", err)
	}
	if err := os.Rename(temporary.Name(), path); err != nil {
		return fmt.Errorf("antigravity: %w", err)
	}
	return nil
}

// readHooks reads a hooks file as its named entries. A missing file has none.
func readHooks(path string) (map[string]json.RawMessage, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]json.RawMessage{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("antigravity: %w", err)
	}
	file := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(raw)) == 0 {
		return file, nil
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("antigravity: %s is not a hooks file Relay can read: %w", path, err)
	}
	if file == nil {
		// The file holds the word null: no entries, like an empty one.
		file = map[string]json.RawMessage{}
	}
	return file, nil
}

// Agent modes Relay may start Antigravity in by itself: each of them leaves
// agy's own checks in place. The switch that removes them is in modes.go,
// and only the person picks it.
var modes = []string{"default", "accept-edits", "auto", "plan"}

// Launch describes how to start Antigravity for one Relay session.
type Launch struct {
	// Executable is the absolute path to agy.
	Executable string
	// Mode is the agent mode. It is always set, because the mode agy picks
	// by itself approves edits and safe commands without asking. The one
	// exception is always-proceed, which the person picks knowing that agy
	// then asks for nothing: it starts agy with its own switch for that and
	// leaves the mode to agy.
	Mode string
	// Model is a model ID from "agy models", such as gemini-4-neon-high.
	// Empty leaves the person's own default in place.
	Model string
	// Conversation resumes an earlier conversation by its ID. Antigravity
	// allocates the ID of a new one itself.
	Conversation string
	// Effort is the reasoning effort: low, medium, high or xhigh. Empty
	// leaves the model's own level in place.
	Effort string
	// Fork carries the conversation named by Conversation on as a copy, and
	// leaves the one it was copied from as it is.
	Fork bool
	// AddDirs are additional directories passed with --add-dir.
	AddDirs []string
	// Sandbox starts agy with --sandbox, and Agent with --agent <name>.
	Sandbox bool
	Agent   string
	// MCPCommand and MCPArgs mount Relay's built-in stdio MCP server via ACP
	// session/new and session/load mcpServers without touching user config.
	MCPCommand string
	MCPArgs    []string
}

// efforts are the reasoning efforts offered until agy has said which ones
// its models have, mildest first.
var efforts = []string{"low", "medium", "high", "xhigh"}

// Efforts returns the reasoning efforts offered until agy has said more.
func Efforts() []string { return slices.Clone(efforts) }

// Check reports what Relay will not start Antigravity with, or nil.
func (l Launch) Check() error {
	if !filepath.IsAbs(l.Executable) {
		return errors.New("antigravity: launch needs an absolute executable path")
	}
	if !slices.Contains(modes, l.Mode) && !Open(l.Mode) {
		return errors.New("antigravity: launch needs an agent mode Relay supports")
	}
	if l.Effort != "" && !models.IsLevel(l.Effort) {
		return errors.New("antigravity: launch needs a reasoning effort Relay supports")
	}
	if l.Conversation != "" && !events.SafeID(l.Conversation) {
		return fmt.Errorf("antigravity: launch: %w", events.ErrUnsafeID)
	}
	for _, dir := range l.AddDirs {
		if !filepath.IsAbs(dir) {
			return errors.New("antigravity: --add-dir paths must be absolute")
		}
	}
	if l.Agent != "" && !events.SafeID(l.Agent) {
		return fmt.Errorf("antigravity: agent: %w", events.ErrUnsafeID)
	}
	return nil
}
