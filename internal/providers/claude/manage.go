package claude

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
)

// pluginRef matches a plugin name or plugin@marketplace identifier.
var pluginRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/-]{0,127}$`)

// cli runs a bounded Claude Code management subcommand (plugin or auth) using
// the same executable and environment as the live session.
func (c *Chat) cli(args ...string) ([]byte, error) {
	if c.Launch.Executable == "" || !filepath.IsAbs(c.Launch.Executable) {
		return nil, errors.New("Claude Code executable is not configured")
	}
	parent := context.Background()
	c.mu.Lock()
	if c.running != nil {
		parent = c.running
	}
	dir := c.Dir
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Launch.Executable, args...)
	cmd.Dir = dir
	if c.Env != nil {
		cmd.Env = c.Env
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return out, errors.New(chat.Clip(msg))
	}
	return out, nil
}

// runPlugin handles /plugin [list|install|uninstall|enable|disable|reload|marketplace ...].
func (c *Chat) runPlugin(args string) error {
	fields := strings.Fields(args)
	if len(fields) == 0 || fields[0] == "list" {
		out, err := c.cli("plugin", "list", "--json")
		if err != nil {
			return err
		}
		c.to.Put(chat.Item{ID: "card:plugin:" + rand.Text(), Kind: chat.KindCard, Card: pluginsCard(out), Done: true})
		return nil
	}
	sub := fields[0]
	switch sub {
	case "reload":
		return c.write(map[string]any{
			"type": "control_request", "request_id": extraRequest + "reload_plugins:" + rand.Text(),
			"request": map[string]any{"subtype": "reload_plugins"},
		})
	case "install", "i", "uninstall", "remove", "enable", "disable", "details":
		if len(fields) != 2 || !pluginRef.MatchString(fields[1]) {
			return fmt.Errorf("use /plugin %s <plugin>", sub)
		}
		verb := sub
		if verb == "i" {
			verb = "install"
		} else if verb == "remove" {
			verb = "uninstall"
		}
		out, err := c.cli("plugin", verb, fields[1])
		if err != nil {
			return err
		}
		if verb == "details" {
			c.to.Put(chat.Item{ID: "card:plugin:" + rand.Text(), Kind: chat.KindCard, Card: &chat.Card{
				Title: "Plugin " + fields[1], Body: strings.TrimSpace(string(out)),
			}, Done: true})
			return nil
		}
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = fmt.Sprintf("Plugin %s: %sd.", fields[1], verb)
		}
		c.to.Put(chat.Item{ID: "notice:plugin:" + rand.Text(), Kind: chat.KindNotice, Text: chat.Clip(msg), Done: true})
		_ = c.write(map[string]any{
			"type": "control_request", "request_id": extraRequest + "reload_plugins:" + rand.Text(),
			"request": map[string]any{"subtype": "reload_plugins"},
		})
		return nil
	case "marketplace":
		action := "list"
		if len(fields) > 1 {
			action = fields[1]
		}
		if action != "list" && action != "update" {
			return errors.New("use /plugin marketplace list or /plugin marketplace update")
		}
		out, err := c.cli("plugin", "marketplace", action)
		if err != nil {
			return err
		}
		c.to.Put(chat.Item{ID: "card:plugin:" + rand.Text(), Kind: chat.KindCard, Card: &chat.Card{
			Title: "Plugin marketplaces", Body: strings.TrimSpace(string(out)),
		}, Done: true})
		return nil
	default:
		return errors.New("use /plugin [list|install|uninstall|enable|disable|reload|marketplace] <name>")
	}
}

type pluginEntry struct {
	ID          string `json:"id"`
	Version     string `json:"version"`
	Scope       string `json:"scope"`
	Enabled     bool   `json:"enabled"`
	DisplayName string `json:"displayName"`
	Summary     string `json:"summary"`
	Category    string `json:"category"`
}

func pluginsCard(raw []byte) *chat.Card {
	var list []pluginEntry
	if json.Unmarshal(raw, &list) != nil {
		return &chat.Card{Title: "Plugins", Body: strings.TrimSpace(string(raw))}
	}
	card := &chat.Card{
		Title: "Plugins",
		Lead:  strconv.Itoa(len(list)) + " installed",
		Actions: []chat.Action{
			{Label: "Reload plugins", Command: "plugin", Args: "reload"},
			{Label: "Marketplaces", Command: "plugin", Args: "marketplace list"},
		},
	}
	if len(list) == 0 {
		card.Lead = "No plugins installed."
		return card
	}
	installed := chat.Section{Title: "Installed"}
	builtin := chat.Section{Title: "Built-in"}
	for _, p := range list {
		state := "disabled"
		toggle := chat.Action{Label: "Enable", Command: "plugin", Args: "enable " + p.ID}
		if p.Enabled {
			state = "enabled"
			toggle = chat.Action{Label: "Disable", Command: "plugin", Args: "disable " + p.ID}
		}
		acts := []chat.Action{toggle}
		if !strings.HasSuffix(p.ID, "@builtin") {
			acts = append(acts, chat.Action{Label: "Uninstall", Command: "plugin", Args: "uninstall " + p.ID, Warn: true})
		}
		row := chat.Row{
			Label:   cmp.Or(p.DisplayName, p.ID),
			Value:   state,
			Note:    strings.TrimSpace(cmp.Or(p.Summary, p.Version) + " · " + p.Scope),
			Actions: acts,
		}
		if strings.HasSuffix(p.ID, "@builtin") {
			builtin.Rows = append(builtin.Rows, row)
		} else {
			installed.Rows = append(installed.Rows, row)
		}
	}
	if len(installed.Rows) > 0 {
		card.Sections = append(card.Sections, installed)
	}
	if len(builtin.Rows) > 0 {
		card.Sections = append(card.Sections, builtin)
	}
	return card
}

// runAuth handles /login [status|<code>] and /logout.
func (c *Chat) runAuth(name, args string) error {
	trimmed := strings.TrimSpace(args)
	if name == "logout" {
		if trimmed != "" {
			return errors.New("/logout takes no arguments")
		}
		out, err := c.cli("auth", "logout")
		if err != nil {
			return err
		}
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = "Signed out of Claude Code."
		}
		c.to.Put(chat.Item{ID: "notice:logout:" + rand.Text(), Kind: chat.KindNotice, Text: chat.Clip(msg), Done: true})
		return nil
	}
	if trimmed == "status" {
		out, err := c.cli("auth", "status")
		if err != nil {
			return err
		}
		var status struct {
			LoggedIn         bool   `json:"loggedIn"`
			AuthMethod       string `json:"authMethod"`
			SubscriptionType string `json:"subscriptionType"`
			PlanTier         string `json:"planTier"`
			Email            string `json:"email"`
		}
		card := &chat.Card{Title: "Claude Code account"}
		if json.Unmarshal(out, &status) == nil {
			state := "Signed out"
			if status.LoggedIn {
				state = "Signed in"
			}
			rows := []chat.Row{{Label: "Status", Value: state}}
			if status.AuthMethod != "" {
				rows = append(rows, chat.Row{Label: "Method", Value: status.AuthMethod})
			}
			if status.SubscriptionType != "" {
				rows = append(rows, chat.Row{Label: "Plan", Value: cmp.Or(status.PlanTier, status.SubscriptionType)})
			}
			if status.Email != "" {
				rows = append(rows, chat.Row{Label: "Account", Value: status.Email})
			}
			card.Sections = []chat.Section{{Rows: rows}}
			if status.LoggedIn {
				card.Actions = []chat.Action{{Label: "Sign out", Command: "logout", Warn: true}}
			} else {
				card.Actions = []chat.Action{{Label: "Sign in", Command: "login"}}
			}
		} else {
			card.Body = strings.TrimSpace(string(out))
		}
		c.to.Put(chat.Item{ID: "card:auth:" + rand.Text(), Kind: chat.KindCard, Card: card, Done: true})
		return nil
	}
	if trimmed != "" {
		return c.write(map[string]any{
			"type": "control_request", "request_id": extraRequest + "login_code:" + rand.Text(),
			"request": map[string]any{"subtype": "claude_oauth_callback", "code": trimmed},
		})
	}
	return c.write(map[string]any{
		"type": "control_request", "request_id": extraRequest + "login:" + rand.Text(),
		"request": map[string]any{"subtype": "claude_authenticate"},
	})
}

// discoverDiskAgents scans .claude/agents and ~/.claude/agents for agent
// markdown files so /agents and @agent mentions work even before initialize
// advertises them.
func (c *Chat) discoverDiskAgents() []agentInfo {
	var dirs []string
	c.mu.Lock()
	dir, home := c.Dir, c.Home
	c.mu.Unlock()
	if dir != "" {
		dirs = append(dirs, filepath.Join(dir, ".claude", "agents"))
	}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".claude", "agents"))
	}
	var out []agentInfo
	seen := map[string]bool{}
	for _, d := range dirs {
		entries, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			name := strings.TrimSuffix(e.Name(), ".md")
			if !agentToken.MatchString(name) || seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, agentInfo{Name: name, Source: d})
		}
	}
	slices.SortFunc(out, func(a, b agentInfo) int { return strings.Compare(a.Name, b.Name) })
	return out
}
