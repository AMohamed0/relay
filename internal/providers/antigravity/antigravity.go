// Package antigravity adapts the Antigravity CLI to Relay: how to launch it
// and how to read what its hooks report.
//
// The hook names and payload fields were verified against Antigravity CLI
// 1.5.30. The payloads captured from that version are in tests/fixtures.
package antigravity

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/events"
)

// Provider is the name Relay stores for Antigravity.
const Provider = "antigravity"

// Reply is what a Relay hook prints for Antigravity: an empty answer, which
// leaves tool results, steps and the stop decision exactly as they were.
const Reply = "{}\n"

// Parse reads one hook payload. It keeps what Relay acts on and drops the
// rest: the prompt, tool arguments and transcript paths stay with Antigravity.
//
// A turn's final message is not in the payload. Antigravity gives it to the
// terminal host as its status message when the turn is done.
func Parse(payload []byte) (events.Event, error) {
	var hook struct {
		Name         string `json:"hookEventName"`
		Conversation string `json:"conversationId"`
		Invocation   *int   `json:"invocationNum"`
		Reason       string `json:"terminationReason"`
		Error        string `json:"error"`
		Tool         struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"toolCall"`
	}
	if err := json.Unmarshal(payload, &hook); err != nil {
		return events.Event{}, fmt.Errorf("antigravity: malformed hook payload: %w", err)
	}
	sum := sha256.Sum256(payload)
	event := events.Event{Provider: Provider, Session: hook.Conversation, Digest: hex.EncodeToString(sum[:])}
	switch hook.Name {
	case "SessionStart":
		event.Kind = events.SessionStarted
	case "PreInvocation":
		// The first model call of a turn is the only sign that a prompt went in.
		if hook.Invocation == nil || *hook.Invocation != 0 {
			return events.Event{}, fmt.Errorf("antigravity: later model call: %w", events.ErrIgnored)
		}
		event.Kind = events.PromptSubmitted
	case "PostToolUse":
		event.Kind, event.Tool, event.ToolUse = events.ToolFinished, hook.Tool.Name, hook.Tool.ID
		if hook.Error != "" {
			event.Kind = events.ToolFailed
		}
	case "Stop":
		event.Kind, event.Detail = events.TurnEnded, hook.Reason
		switch hook.Reason {
		case "ERROR":
			event.Kind = events.TurnFailed
		case "USER_CANCELED":
			event.Kind = events.Interrupted
		}
	default:
		return events.Event{}, fmt.Errorf("antigravity: hook %q: %w", hook.Name, events.ErrIgnored)
	}
	if event.Session == "" {
		return events.Event{}, errors.New("antigravity: hook payload has no conversation")
	}
	return event, nil
}

// entryName is the key of Relay's entry in an Antigravity hooks file.
const entryName = "relay"

// Hooks returns a hooks file that makes Antigravity report to Relay, holding
// Relay's entry and nothing else. reporter is the absolute path to the relay
// executable. Antigravity reads hooks from <workspace>/.agents/hooks.json or
// ~/.gemini/config/hooks.json, never from its settings.
func Hooks(reporter string) ([]byte, error) {
	entry, err := entry(reporter)
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(map[string]json.RawMessage{entryName: entry}, "", "  ")
}

// entry is Relay's own entry in a hooks file.
//
// PreToolUse is left out on purpose: a hook there must answer with a
// permission decision, and Relay never decides a provider's permissions.
func entry(reporter string) (json.RawMessage, error) {
	if !filepath.IsAbs(reporter) {
		return nil, errors.New("antigravity: hooks need an absolute reporter path")
	}
	type handler struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	}
	type matched struct {
		Matcher string    `json:"matcher"`
		Hooks   []handler `json:"hooks"`
	}
	report := []handler{{Type: "command", Command: shellQuote(reporter) + " hook " + Provider, Timeout: 10}}
	return json.Marshal(map[string]any{
		"SessionStart":  report,
		"PreInvocation": report,
		"PostToolUse":   []matched{{Matcher: "*", Hooks: report}},
		"Stop":          report,
	})
}

// Installed reports whether the hooks file at path holds Relay's entry as it
// is now. A missing file, or an entry for an older reporter, is not installed.
func Installed(path, reporter string) (bool, error) {
	want, err := entry(reporter)
	if err != nil {
		return false, err
	}
	file, err := readHooks(path)
	if err != nil {
		return false, err
	}
	var have, wanted any
	if json.Unmarshal(file[entryName], &have) != nil || json.Unmarshal(want, &wanted) != nil {
		// An entry that cannot be read is not Relay's as it is now. That is an answer, not a failure.
		return false, nil //nolint:nilerr
	}
	return reflect.DeepEqual(have, wanted), nil
}

// Install puts Relay's entry in the hooks file at path, creating the file if
// need be. Every other entry in the file is left exactly as it was. A file
// that is not a hooks file is refused and not touched.
func Install(path, reporter string) error {
	want, err := entry(reporter)
	if err != nil {
		return err
	}
	path = resolveHooks(path)
	file, err := readHooks(path)
	if err != nil {
		return err
	}
	if have, taken := file[entryName]; taken && !isRelays(have) {
		return fmt.Errorf("antigravity: %s already has an entry named %q that Relay did not write, and it is left as it is", path, entryName)
	}
	file[entryName] = want
	return writeHooks(path, file)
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
	// A settings folder Relay has to make is the person's alone.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("antigravity: %w", err)
	}
	// A file that is there keeps who may read it. A new one is the person's alone.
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
		return nil, fmt.Errorf("antigravity: %s is not a hooks file Relay can add to: %w", path, err)
	}
	if file == nil {
		// The file holds the word null: no entries, like an empty one.
		file = map[string]json.RawMessage{}
	}
	return file, nil
}

// Agent modes Relay may start Antigravity in.
var modes = []string{"accept-edits", "auto", "plan"}

// Launch describes how to start Antigravity for one Relay session.
type Launch struct {
	// Executable is the absolute path to agy.
	Executable string
	// Mode is the agent mode. It is always passed, because the default mode
	// approves edits and safe commands without asking.
	Mode string
	// Model is a model ID from "agy models", such as gemini-4-neon-high.
	// Empty leaves the person's own default in place.
	Model string
	// Conversation resumes an earlier conversation by its ID. Antigravity
	// allocates the ID of a new one itself, and Relay learns it from the first hook.
	Conversation string
	// Effort is the reasoning effort: low, medium, high, xhigh or max. Empty
	// leaves the model's own level in place.
	Effort string
}

// efforts are the reasoning efforts Relay passes to Antigravity.
var efforts = []string{"low", "medium", "high", "xhigh", "max"}

// Efforts returns the reasoning efforts Relay passes to Antigravity.
func Efforts() []string { return slices.Clone(efforts) }

// Check reports what Relay will not start Antigravity with, or nil.
func (l Launch) Check() error {
	_, err := l.Argv()
	return err
}

// Argv returns the program and arguments to hand to the terminal host.
func (l Launch) Argv() ([]string, error) {
	if !filepath.IsAbs(l.Executable) {
		return nil, errors.New("antigravity: launch needs an absolute executable path")
	}
	if !slices.Contains(modes, l.Mode) {
		return nil, errors.New("antigravity: launch needs an agent mode Relay supports")
	}
	argv := []string{l.Executable, "--mode", l.Mode}
	if l.Model != "" {
		argv = append(argv, "--model", l.Model)
	}
	if l.Effort != "" {
		if !slices.Contains(efforts, l.Effort) {
			return nil, errors.New("antigravity: launch needs a reasoning effort Relay supports")
		}
		argv = append(argv, "--effort", l.Effort)
	}
	if l.Conversation != "" {
		if !events.SafeID(l.Conversation) {
			return nil, fmt.Errorf("antigravity: launch: %w", events.ErrUnsafeID)
		}
		argv = append(argv, "--conversation", l.Conversation)
	}
	return argv, nil
}

// shellQuote makes a path safe as one word of a POSIX shell command.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
