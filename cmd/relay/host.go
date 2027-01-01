package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/mcpserver"
	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/notify"
	"github.com/AMohamed0/relay/internal/providers/antigravity"
	"github.com/AMohamed0/relay/internal/providers/claude"
	"github.com/AMohamed0/relay/internal/providers/codex"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/usage"
)

// host runs one session's provider without its screen. Relay's core starts
// it in the session's terminal, where the provider's own program used to
// run, so to the core it is that program: it reports the provider's status
// the way a provider does, and what the core types into it is passed on as a
// message. The window follows the conversation on a socket of the session's own.
//
// RELAY_SESSION names the session and RELAY_CHATS the folder its socket goes
// in, as Relay set them when it started the session.
func host(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	flags := flag.NewFlagSet("host", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	executable := flags.String("executable", "", "the provider's program")
	settings := flags.String("settings", "", "a settings file for the provider")
	mode := flags.String("mode", "", "how much the provider may do without asking")
	model := flags.String("model", "", "the provider's model")
	effort := flags.String("effort", "", "the thinking level")
	resume := flags.String("resume", "", "a conversation to carry on")
	fork := flags.Bool("fork", false, "carry the conversation on as a copy")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
		return errUsage
	}
	// The provider, and everything it runs, starts from the person's own
	// settings folders, not the ones the core keeps for itself.
	if err := session.LeaveCoreFolders(os.Getenv("RELAY_SOCKET")); err != nil {
		return err
	}
	session, chats := os.Getenv("RELAY_SESSION"), os.Getenv("RELAY_CHATS")
	if session == "" || chats == "" {
		return errors.New("host: this is not a session Relay started")
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	reporter, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(reporter); err == nil {
		reporter = resolved
	}
	isWorker := os.Getenv("RELAY_TASK") != "" && os.Getenv("RELAY_ATTEMPT") != ""
	unattended := os.Getenv("RELAY_UNATTENDED") != ""
	policy := mcpserver.PolicyInstructions(isWorker, installedHarnesses(os.Getenv("PATH")))
	var mcpArgs []string
	if reporter != "" {
		mcpArgs = []string{"mcp"}
	}
	var driver chat.Driver
	provider := args[0]
	switch provider {
	case claude.Provider:
		mcpPath := ""
		if reporter != "" && *settings != "" {
			if cfg, err := claude.MCPConfigJSON(reporter); err == nil {
				candidate := filepath.Join(filepath.Dir(*settings), "claude-mcp.json")
				if writeHostFile(candidate, cfg) == nil {
					mcpPath = candidate
				}
			}
		}
		driver = &claude.Chat{Dir: dir, Home: home, Launch: claude.Launch{
			Executable: *executable, Settings: *settings, Mode: *mode, Model: *model, Effort: *effort, Resume: *resume, Fork: *fork,
			MCPConfig: mcpPath, AppendSystemPrompt: policy, Unattended: unattended,
		}}
	case codex.Provider:
		driver = &codex.Chat{Dir: dir, Home: home, Launch: codex.Launch{
			Executable: *executable, Sandbox: *mode, Model: *model, Effort: *effort, Resume: *resume, Fork: *fork,
			DeveloperInstructions: policy, MCPCommand: reporter, MCPArgs: mcpArgs, Unattended: unattended,
		}}
	case antigravity.Provider:
		driver = &antigravity.Chat{Dir: dir, Home: home, Launch: antigravity.Launch{
			Executable: *executable, Mode: *mode, Model: *model, Effort: *effort, Conversation: *resume, Fork: *fork,
			MCPCommand: reporter, MCPArgs: mcpArgs,
		}}
	default:
		return fmt.Errorf("host: no provider named %q", provider)
	}

	store, err := open(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	// A worker's brief is Relay's own and nobody sends it again, so it stays
	// waiting. So does a message for a conversation that is carried on.
	if agy, ok := driver.(*antigravity.Chat); ok && !isWorker && *resume == "" {
		agy.First = func() string {
			text, err := store.TakePrompt(ctx, session)
			if err != nil {
				fmt.Fprintln(os.Stderr, "relay host:", err)
			}
			return text
		}
	}
	// A command of the provider's own program is for a person to answer. A
	// worker has nobody, and neither has a session that runs by itself.
	if !isWorker && !unattended {
		menu, err := store.Menu(ctx, provider)
		if err != nil {
			fmt.Fprintln(os.Stderr, "relay host:", err)
		}
		switch one := driver.(type) {
		case *codex.Chat:
			one.Terminal, one.Menu = filepath.Join(chats, session+".cli"), menu
		case *claude.Chat:
			one.Terminal, one.Menu = true, menu
		case *antigravity.Chat:
			one.Terminal, one.Menu = true, menu
		}
	}
	told := os.Getenv("RELAY_NOTIFY")
	one := &chat.Host{
		Driver:   driver,
		Terminal: os.Stdout,
		Setup:    setupFor(ctx, store, session, dir),
		Keep: func(s chat.Settings) {
			if !startable(s.Model) {
				s.Model = *model
			}
			changed, err := store.KeepSettings(context.WithoutCancel(ctx), session, s.Mode, s.Model, s.Effort)
			if err != nil {
				fmt.Fprintln(os.Stderr, "relay host:", err)
			} else if changed {
				notify.Send(told, session)
			}
		},
		Background: func(running bool) {
			// A failure leaves the session shown as finished, as its turn is.
			if err := store.SetSessionBackground(context.WithoutCancel(ctx), session, running); err != nil {
				fmt.Fprintln(os.Stderr, "relay host:", err)
				return
			}
			notify.Send(told, session)
		},
		Record: func(e events.Event) {
			// Stored, the ID is given back to the provider when the session is resumed.
			if !events.SafeID(e.Session) {
				return
			}
			if isWorker && e.Kind == events.PromptSubmitted {
				// The answer to a worker's question changes its task as well.
				defer notify.Send(told, notify.Inbox)
			}
			if stored, err := store.Record(context.WithoutCancel(ctx), session, e, time.Now()); err != nil {
				fmt.Fprintln(os.Stderr, "relay host:", err)
			} else if stored {
				notify.Send(told, session)
				if e.QuotaRejected() {
					notify.Send(told, notify.Quota)
				}
				if e.Kind == events.TurnEnded {
					notify.Send(told, notify.Turn)
				}
			}
		},
		Catalogue: func(list models.List) {
			// A session's tool speaks for its own models only.
			from, err := store.Session(ctx, session)
			if err != nil || from.Provider != list.Provider {
				return
			}
			if err := store.SetModels(ctx, list); err != nil {
				fmt.Fprintln(os.Stderr, "relay host:", err)
				return
			}
			notify.Send(told, notify.Models)
		},
		Learnt: func(menu chat.Menu) {
			if err := store.SetMenu(context.WithoutCancel(ctx), menu); err != nil {
				fmt.Fprintln(os.Stderr, "relay host:", err)
			}
		},
		Limits: func(readings []usage.Reading) {
			// A provider speaks for its own limits only, and only while its
			// session is open.
			from, err := store.Session(ctx, session)
			if err != nil || !from.Ended.IsZero() {
				return
			}
			own := readings[:0]
			for _, r := range readings {
				if r.Provider == from.Provider {
					own = append(own, r)
				}
			}
			if len(own) == 0 {
				return
			}
			if err := store.RecordUsage(ctx, own, time.Now()); err != nil {
				fmt.Fprintln(os.Stderr, "relay host:", err)
				return
			}
			notify.Send(told, notify.Usage)
		},
	}

	go recordVersion(ctx, store, one, provider, session, *executable)

	// RELAY_APP names the app's own program, as the app set it when it
	// started this session. It is the only program the host lets in.
	return one.Run(ctx, chats, session, os.Getenv("RELAY_APP"))
}

// startable reports whether a model's name can be handed back to the
// provider's program as an argument. Some hold more than an ID does, such as
// a size in brackets or a cloud's own path.
func startable(model string) bool {
	return !strings.HasPrefix(model, "-") && strings.IndexFunc(model, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

// recordVersion keeps the version of the program a session's host starts,
// so the app can tell when a newer one has been installed since, and says in
// the conversation when it is not the version the session ran before. It is
// read beside the provider starting, which never waits for it.
func recordVersion(ctx context.Context, store *storage.Store, one *chat.Host, provider, id, executable string) {
	version, _ := session.Version(ctx, executable)
	from, err := store.Session(ctx, id)
	if err != nil {
		return
	}
	if from.Version != "" && version != "" && from.Version != version {
		one.Open(chat.Item{ID: "version:" + version, Kind: chat.KindNotice, Text: moved(provider, from.Version, version), Done: true})
	}
	if err := store.SetSessionVersion(ctx, id, version); err != nil {
		fmt.Fprintln(os.Stderr, "relay host:", err)
	}
}

// toolNames are the providers' programs as the window names them.
var toolNames = map[string]string{claude.Provider: "Claude Code", codex.Provider: "Codex", antigravity.Provider: "Antigravity"}

// moved says in the conversation that its program is now another version.
func moved(provider, from, to string) string {
	return fmt.Sprintf("Now on %s %s, was %s", cmp.Or(toolNames[provider], provider), to, from)
}

// setupFor returns the workspace's setup command when this session works in
// a worktree of its own that has not been set up yet. The command is the
// person's, from Settings, and runs only in a folder Relay made.
func setupFor(ctx context.Context, store *storage.Store, session, dir string) *chat.Setup {
	tree, err := store.SessionWorktree(ctx, session)
	if err != nil || tree.Writer != session || !tree.SetUp.IsZero() {
		return nil
	}
	workspace, err := store.Workspace(ctx, tree.Workspace)
	if err != nil || !workspace.Trusted || workspace.Setup == "" {
		return nil
	}
	here, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil
	}
	if there, err := filepath.EvalSymlinks(tree.Path); err != nil || there != here {
		return nil
	}
	return &chat.Setup{
		Command: workspace.Setup,
		Dir:     tree.Path,
		Done:    func() error { return store.WorktreeSetUp(ctx, tree.Path, time.Now()) },
	}
}

func installedHarnesses(path string) []string {
	var out []string
	for _, p := range []struct{ name, bin string }{
		{"claude", "claude"}, {"codex", "codex"}, {"antigravity", "agy"},
	} {
		if _, err := session.Find(path, p.bin); err == nil {
			out = append(out, p.name)
		}
	}
	return out
}

func writeHostFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
