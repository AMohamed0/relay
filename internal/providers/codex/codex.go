// Package codex adapts the Codex CLI to Relay: how to start it without its
// screen, how to read the conversation it reports, and how to ask it what is
// left of the account's limits.
package codex

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/AMohamed0/relay/internal/events"
)

// Provider is the name Relay stores for Codex.
const Provider = "codex"

// Sandboxes Relay may start Codex in by itself: each of them leaves Codex's
// own limits in place. The one that removes them is in modes.go, and only
// the person picks it.
var sandboxes = []string{"read-only", "workspace-write"}

// Launch describes how to start Codex for one Relay session.
type Launch struct {
	// Executable is the absolute path to codex.
	Executable string
	// Sandbox is read-only, workspace-write or, when the person picked it,
	// danger-full-access.
	Sandbox string
	// Model is a model name such as gpt-6.2-sol. Empty leaves the person's
	// own default in place.
	Model string
	// Resume is the ID of an earlier session to carry on with.
	Resume string
	// Effort is the reasoning effort: low, medium, high or xhigh. Empty
	// leaves the person's own default in place.
	Effort string
	// Fork carries the thread named by Resume on as a copy, and leaves the
	// one it was copied from as it is.
	Fork bool
	// DeveloperInstructions is passed session-scoped on thread/start and
	// thread/resume without modifying the user's AGENTS.md or config.toml.
	DeveloperInstructions string
	// MCPCommand and MCPArgs mount Relay's built-in stdio MCP server via
	// session-scoped thread config overrides.
	MCPCommand string
	MCPArgs    []string
	// Unattended starts a session nobody watches: Codex's own reviewer
	// decides what Codex would ask, as in its "Approve for me" permissions.
	// The sandbox stays the one named.
	Unattended bool
}

// efforts are the reasoning efforts Relay passes to Codex.
var efforts = []string{"low", "medium", "high", "xhigh"}

// Efforts returns the reasoning efforts Relay passes to Codex.
func Efforts() []string { return slices.Clone(efforts) }

// further are the efforts Codex offers in a running thread for some models.
// Relay offers none of them for a new session, and takes one only so that a
// session the person changed to it can be started again at it.
var further = []string{"minimal", "max", "ultra"}

// startable reports whether a session can be started at an effort.
func startable(effort string) bool {
	return effort == "" || slices.Contains(efforts, effort) || slices.Contains(further, effort)
}

// Check reports what Relay will not start Codex with, or nil.
func (l Launch) Check() error {
	if !filepath.IsAbs(l.Executable) {
		return errors.New("codex: launch needs an absolute executable path")
	}
	if !slices.Contains(sandboxes, l.Sandbox) && !Open(l.Sandbox) {
		return errors.New("codex: launch needs a sandbox Relay supports")
	}
	if l.Resume != "" && !events.SafeID(l.Resume) {
		return fmt.Errorf("codex: launch: %w", events.ErrUnsafeID)
	}
	if !startable(l.Effort) {
		return errors.New("codex: launch needs a reasoning effort Relay supports")
	}
	return nil
}
