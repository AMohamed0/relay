package codex

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// requests are what Relay asks of Codex's app server. A test holds the list
// to the code.
var requests = []string{
	"account/login/start", "account/logout", "account/rateLimits/read", "account/read", "app/installed", "config/mcpServer/reload", "config/read",
	"experimentalFeature/list", "hooks/list", "mcpServer/oauth/login", "mcpServerStatus/list", "memory/reset", "memory/status", "model/list",
	"plugin/install", "plugin/installed", "plugin/list", "plugin/uninstall", "review/start", "skills/list", "thread/approveGuardianDeniedAction",
	"thread/backgroundTerminals/clean", "thread/backgroundTerminals/list", "thread/backgroundTerminals/terminate", "thread/compact/start",
	"thread/fork", "thread/goal/clear", "thread/goal/get", "thread/goal/set", "thread/list", "thread/loaded/list", "thread/memoryMode/set",
	"thread/queue/add", "thread/queue/delete", "thread/queue/list", "thread/read", "thread/resume", "thread/revert", "thread/settings/update",
	"thread/shellCommand", "thread/start", "thread/turns/list", "thread/unarchive", "turn/interrupt", "turn/settings/update", "turn/start", "turn/steer",
}

// check compares them with the protocol this version of Codex publishes, and
// says which are gone.
func (c *Chat) check() string {
	dir, err := os.MkdirTemp("", "relay-codex-protocol-")
	if err != nil {
		return ""
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, c.Launch.Executable, "app-server", "generate-json-schema", "--experimental", "--out", dir)
	cmd.Env = c.Env
	if cmd.Run() != nil {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(dir, "ClientRequest.json"))
	if err != nil {
		return ""
	}
	gone := missing(raw)
	if len(gone) == 0 {
		return ""
	}
	return "Codex " + userAgentVersion(c.version) + " no longer takes some of what Relay asks of it, so the features that need it will not work until Relay is updated: " + strings.Join(gone, ", ") + "."
}

// missing are the requests a published protocol does not have. One that
// cannot be read says nothing.
func missing(protocol []byte) []string {
	var all struct {
		OneOf []struct {
			Properties struct {
				Method struct {
					Enum []string `json:"enum"`
				} `json:"method"`
			} `json:"properties"`
		} `json:"oneOf"`
	}
	if json.Unmarshal(protocol, &all) != nil {
		return nil
	}
	known := map[string]bool{}
	for _, one := range all.OneOf {
		for _, name := range one.Properties.Method.Enum {
			known[name] = true
		}
	}
	if len(known) == 0 {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(requests), func(name string) bool { return known[name] })
}
