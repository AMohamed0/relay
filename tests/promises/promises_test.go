// Package promises holds the checks that keep Relay to what its README says
// it will not do. They read the source: a change that breaks a promise fails
// here even when every other test still passes.
//
// Each check has a list of what is allowed. Adding to a list is how a change
// says, in review, that it meant to widen what Relay does.
package promises

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// root is the repository's top folder.
const root = "../.."

// source parses every Go file of the app and the reporter, tests left out.
func source(t *testing.T) (*token.FileSet, map[string]*ast.File) {
	t.Helper()
	set := token.NewFileSet()
	files := map[string]*ast.File{}
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(set, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			name, _ := filepath.Rel(root, path)
			files[filepath.ToSlash(name)] = file
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(files) < 30 {
		t.Fatalf("only %d source files were found, so the checks would pass on nothing", len(files))
	}
	return set, files
}

// text returns a string literal's value, or false for anything else.
func text(node ast.Expr) (string, bool) {
	lit, ok := node.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(lit.Value)
	return value, err == nil
}

// selector reports whether a call is to pkg.name, such as exec.Command.
func selector(call *ast.CallExpr, pkg string, names ...string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	from, ok := sel.X.(*ast.Ident)
	return ok && from.Name == pkg && slices.Contains(names, sel.Sel.Name)
}

// Relay starts other programs in a handful of places: Git, Herdr Core, each
// provider without its screen, a provider's own usage command and the login
// shell for its PATH among them. A new place has to be added here, which is
// the moment to ask what it runs and on whose word.
func TestRelayStartsProgramsOnlyWhereListed(t *testing.T) {
	allowed := map[string]int{
		"internal/app/reopen_darwin.go":             5, // macOS upgrade dialog, inspect the installed bundle, copy and verify the selected build, then open Relay.
		"internal/chat/setup.go":                    1, // The workspace's setup command the person saved in Settings, once per new session folder, with a deadline and bounded output.
		"internal/chat/shell.go":                    1, // The person's own command, typed after "!" in the message box, with a deadline and bounded output.
		"internal/crash/monitor.go":                 1, // Relay itself reads a private runtime crash pipe, with a bounded buffer.
		"internal/desktop/capture_darwin.go":        1, // macOS screencapture -i -x for an interactive region screenshot the person triggers.
		"internal/desktop/pull.go":                  1, // gh reads the open PR on GitHub.com with a deadline and a fixed query.
		"internal/desktop/reviews_darwin.go":        1, // lsof, which only says what listens on one port of this Mac, with a deadline.
		"internal/integration/cli.go":               1, // Opt-in, ephemeral, restricted helper in an empty folder, prompt on stdin and a deadline.
		"internal/providers/claude/chat.go":         1, // Claude Code without its screen, in a mode Relay offers, asking through Relay
		"internal/providers/claude/manage.go":       1, // claude plugin and claude auth subcommands with a timeout, only when the person runs them
		"internal/providers/claude/models.go":       1, // Claude Code without its screen, asked only initialize for its models: no prompt, hooks off, no MCP, an empty folder, nothing saved
		"internal/providers/antigravity/models.go":  1, // agy models, which only lists them
		"internal/providers/antigravity/chat.go":    1, // agy acp: Antigravity without its screen, in a mode Relay offers, asking through Relay
		"internal/providers/antigravity/parity.go":  1, // agy mcp, plugin, agent, login and /credits subcommands with a timeout, only when the person runs them
		"internal/providers/codex/chat.go":          1, // codex app-server: Codex without its screen, in a sandbox Relay offers, asking through Relay
		"internal/providers/codex/protocol.go":      1, // codex app-server generate-json-schema, which only writes its protocol to a temporary folder, once for each version
		"internal/providers/antigravity/earlier.go": 1, // agy acp, asked only for the list of earlier conversations
		"internal/providers/antigravity/usage.go":   1, // agy usage --json
		"internal/providers/codex/usage.go":         1, // codex app-server, for its limits
		"internal/repo/repo.go":                     1, // git, to look
		"internal/document/older.go":                1, // macOS's textutil, which turns an old document the person attached into text and loads nothing it links to
		"internal/screen/term.go":                   1, // a provider's own program in a terminal nobody sees, for a command the person picked that only it has, or to dictate
		"internal/session/environment.go":           1, // the login shell, for its PATH
		"internal/session/version.go":               1, // a provider's program with --version, which only prints it
		"internal/task/task.go":                     1, // git, to make a worktree
		"internal/terminal/core.go":                 2, // Herdr Core: its version, and its own commands
	}
	_, files := source(t)
	found := map[string]int{}
	for name, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			if selector(call, "exec", "Command", "CommandContext") {
				found[name]++
			}
			if selector(call, "os", "StartProcess") || selector(call, "syscall", "Exec", "ForkExec", "StartProcess") {
				t.Errorf("%s starts a program without os/exec, which nothing in Relay may do", name)
			}
			return true
		})
	}
	for name, count := range found {
		if allowed[name] != count {
			t.Errorf("%s starts a program in %d places, and %d are listed. Check what it runs, then list it here", name, count, allowed[name])
		}
	}
	for name, count := range allowed {
		if found[name] != count {
			t.Errorf("%s is listed as starting a program in %d places and does so in %d. Bring the list up to date", name, count, found[name])
		}
	}
}

// gitCommands checks the commands given to Git through the named function of
// each file.
func gitCommands(t *testing.T, files map[string]*ast.File, allowed []string, where map[string]string) {
	t.Helper()
	var used []string
	for name, function := range where {
		file, ok := files[name]
		if !ok {
			t.Fatalf("%s is gone. Say here where Git is run now", name)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			called := ""
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				called = fun.Name
			case *ast.SelectorExpr:
				called = fun.Sel.Name
			}
			if called != function {
				return true
			}
			// The command is the first word given as text, and for
			// "worktree" or "remote" the word after it.
			for i, arg := range call.Args {
				word, ok := text(arg)
				if !ok || word == "" {
					continue
				}
				if (word == "worktree" || word == "remote") && i+1 < len(call.Args) {
					if next, ok := text(call.Args[i+1]); ok {
						word += " " + next
					}
				}
				used = append(used, word)
				break
			}
			return true
		})
	}
	sort.Strings(used)
	used = slices.Compact(used)
	if !slices.Equal(used, allowed) {
		t.Errorf("Relay gives Git the commands %q, and the ones it may give are %q", used, allowed)
	}
}

// Relay runs Git to look, and to make a worktree and branch for a session
// that writes. It never merges or pushes. It removes only a worktree it made:
// with "worktree remove" and no --force once the work is in a merged pull
// request, or with --force when the person asked to discard it; and the
// branch only with "branch -d", which Git refuses while it holds unmerged
// commits. A fork's folder is a copy of its source's: "stash create" only
// writes an object of the source's changes, and "stash apply" puts them in
// the new folder. A session's own folder starts from the latest main, so
// "fetch" brings in main and missing linked PR commits, and moves
// neither the checkout nor its branches. "rev-list" only counts and dates
// commits: how far a session's folder is behind main, and how old the main
// it started from is.
// A project without a Git commit is compared in from a private copy, which is
// a repository of Relay's own under its support folder. Only copy.go writes
// to that one, with --git-dir naming it: the project gets no repository, its
// files are only read into the copy, and a branch goes with "branch -D" once
// the person let its folder go.
// The places that run Git are read for the commands they give it.
func TestRelayRunsGitOnlyToLookAndToMakeAWorktree(t *testing.T) {
	checkouts := []string{"branch", "diff", "fetch", "hash-object", "ls-files", "merge-base", "remote get-url", "rev-list", "rev-parse", "stash", "symbolic-ref", "worktree add", "worktree prune", "worktree remove"}
	copies := []string{"branch", "checkout-index", "commit-tree", "config", "diff-tree", "init", "ls-files", "ls-tree", "update-index", "update-ref", "worktree list", "write-tree"}
	_, files := source(t)
	gitCommands(t, files, checkouts, map[string]string{"internal/repo/repo.go": "run", "internal/task/task.go": "git"})
	gitCommands(t, files, copies, map[string]string{"internal/task/copy.go": "git"})
	// Git is started in one place, which only those functions reach.
	fed := map[string]int{}
	for name, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				if fun, ok := call.Fun.(*ast.Ident); ok && fun.Name == "gitFed" {
					fed[name]++
				}
			}
			return true
		})
	}
	if !maps.Equal(fed, map[string]int{"internal/task/task.go": 1, "internal/task/copy.go": 1}) {
		t.Errorf("gitFed is called in %v, and only git in task.go and copy.go may", fed)
	}
	// Nowhere else looks Git up to run it.
	lookups := map[string]bool{}
	for name, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Executable" {
				if program, ok := text(call.Args[0]); ok && program == "git" {
					lookups[name] = true
				}
			}
			return true
		})
	}
	want := []string{"internal/desktop/repositories.go", "internal/handoff/checkpoint.go", "internal/task/task.go"}
	var got []string
	for name := range lookups {
		got = append(got, name)
	}
	sort.Strings(got)
	if !slices.Equal(got, want) {
		t.Errorf("Git is looked up in %q, and the places listed are %q. A new one must go through the two functions read above", got, want)
	}
}

// A provider's mode that skips its own checks is the person's to pick, for
// one session at a time: Claude Code's bypass permissions, Codex's full
// access, and agy started with its switch that approves everything. Relay
// never puts a session in one by itself. So the modes Relay may start a
// provider in for its own purposes (a worker, a handoff, Autopilot) are a
// fixed list of modes that ask, each mode that skips is named in its
// provider's one file and nowhere else, a session is started in one only
// through the window's own call, and a running session's mode is changed
// only by the window's own call too.
func TestOnlyThePersonPutsASessionInAModeThatSkipsAProvidersChecks(t *testing.T) {
	_, files := source(t)
	lists := map[string][]string{
		"internal/providers/claude/launch.go:modes":           {"acceptEdits", "auto", "dontAsk", "manual", "plan"},
		"internal/providers/codex/codex.go:sandboxes":         {"read-only", "workspace-write"},
		"internal/providers/antigravity/antigravity.go:modes": {"accept-edits", "auto", "default", "plan"},
	}
	for key, want := range lists {
		name, variable, _ := strings.Cut(key, ":")
		var got []string
		found := false
		for _, decl := range files[name].Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				value := spec.(*ast.ValueSpec)
				if len(value.Names) != 1 || value.Names[0].Name != variable || len(value.Values) != 1 {
					continue
				}
				list, ok := value.Values[0].(*ast.CompositeLit)
				if !ok {
					continue
				}
				found = true
				for _, element := range list.Elts {
					if mode, ok := text(element); ok {
						got = append(got, mode)
					}
				}
			}
		}
		sort.Strings(got)
		if !found || !slices.Equal(got, want) {
			t.Errorf("%s lists %q, and the modes Relay may start that provider in by itself are %q", key, got, want)
		}
	}

	// Each word that names a way around a provider's checks, and the files
	// that may hold it: where that provider's own mode for it is defined.
	// Anywhere else, the word would be a second road to the same mode. Git's --force is for one
	// thing only: removing a worktree whose changes the person chose to
	// discard.
	skipping := map[string][]string{
		"bypasspermissions":  {"internal/providers/claude/modes.go"},
		"bypass-permissions": nil,
		"danger-full-access": {"internal/providers/codex/modes.go"},
		"dangerously":        {"internal/providers/antigravity/modes.go", "internal/providers/claude/modes.go"},
		"skip-permissions":   {"internal/providers/antigravity/modes.go", "internal/providers/claude/modes.go"},
		"always-proceed":     {"internal/providers/antigravity/modes.go"},
		"yolo":               nil,
		"--no-verify":        nil,
		"--force":            {"internal/task/task.go"},
		"full-auto":          nil,
	}
	// started counts where a session is asked for with the person's own
	// pick of mode, set counts where a provider is handed a new mode, and
	// built where the command that carries one is named.
	started, set, built := map[string]int{}, map[string]int{}, map[string]int{}
	for name, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.BasicLit:
				value, ok := text(n)
				if !ok {
					return true
				}
				lower := strings.ToLower(value)
				for word, where := range skipping {
					if strings.Contains(lower, word) && !slices.Contains(where, name) {
						t.Errorf("%s holds the text %q, which names a way around a provider's checks (%s). Only %q may", name, value, word, where)
					}
				}
				// Codex's approval policy "never" stops it asking at all. It
				// belongs to full access and to nothing else.
				if value == "never" && name != "internal/providers/codex/modes.go" {
					t.Errorf("%s holds the text \"never\". As Codex's approval policy it stops Codex from asking the person", name)
				}
			case *ast.KeyValueExpr:
				key, isKey := n.Key.(*ast.Ident)
				value, isValue := n.Value.(*ast.Ident)
				if isKey && isValue && key.Name == "Open" && value.Name == "true" && !strings.HasSuffix(name, "/modes.go") {
					started[name]++
				}
			case *ast.CallExpr:
				if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "SetMode" {
					set[name]++
				}
			case *ast.SelectorExpr:
				if from, ok := n.X.(*ast.Ident); ok && from.Name == "chat" && n.Sel.Name == "OpMode" {
					built[name]++
				}
			}
			return true
		})
	}
	for _, check := range []struct {
		what         string
		found, known map[string]int
	}{
		// The window's own call to start a session is the one place that
		// says the person picked the mode.
		{"starts a session with the person's own pick of mode", started, map[string]int{"internal/desktop/sessions.go": 1}},
		// The host hands a provider the mode the window sent. Codex's own
		// /permissions command and Claude Code's /plan, which only the window
		// can run, are the others. /plan asks only for plan mode.
		{"hands a provider a new mode", set, map[string]int{"internal/chat/host.go": 1, "internal/providers/codex/slash.go": 1, "internal/providers/claude/extras.go": 1}},
		{"builds a change of mode", built, map[string]int{"internal/desktop/chats.go": 1}},
	} {
		for name, count := range check.found {
			if check.known[name] != count {
				t.Errorf("%s %s in %d places, and %d are listed. Only the person's pick in the window may", name, check.what, count, check.known[name])
			}
		}
		for name, count := range check.known {
			if check.found[name] != count {
				t.Errorf("%s is listed as one that %s in %d places and does so in %d. Bring the list up to date", name, check.what, count, check.found[name])
			}
		}
	}
	// Whoever asks the launcher for a session without saying the person
	// picked its mode is refused one that skips checks.
	launcher := false
	ast.Inspect(files["internal/session/launcher.go"], func(node ast.Node) bool {
		if fn, ok := node.(*ast.FuncDecl); ok && fn.Name.Name == "Prepare" {
			ast.Inspect(fn.Body, func(inner ast.Node) bool {
				if id, ok := inner.(*ast.Ident); ok && id.Name == "ErrOpen" {
					launcher = true
				}
				return true
			})
		}
		return true
	})
	if !launcher {
		t.Error("the launcher no longer refuses a mode that skips checks when the person did not pick it")
	}
	// What the core types into a session is a message. It changes no mode.
	for _, name := range []string{"internal/chat/run.go", "internal/chat/typed.go"} {
		ast.Inspect(files[name], func(node ast.Node) bool {
			if id, ok := node.(*ast.Ident); ok && (id.Name == "SetMode" || id.Name == "OpMode") {
				t.Errorf("%s names %s. What is typed into a session is only ever a message", name, id.Name)
			}
			return true
		})
	}

	// The window holds no mode of its own: each comes from its provider's
	// driver, with the provider's warning. A mode is changed from the mode
	// line under the message box alone.
	window, err := filepath.Glob(filepath.Join(root, "frontend", "src", "*.ts*"))
	if err != nil || len(window) < 10 {
		t.Fatalf("the window's source: %d files, %v", len(window), err)
	}
	for _, path := range window {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		lower := strings.ToLower(string(data))
		for word := range skipping {
			if strings.Contains(lower, word) {
				t.Errorf("%s names a way around a provider's checks (%s). The window shows only what a provider's driver tells it", filepath.Base(path), word)
			}
		}
		if strings.Contains(string(data), "Chats.Mode(") && filepath.Base(path) != "Modes.tsx" {
			t.Errorf("%s changes a provider's mode. Only the mode line may, when the person picks one", filepath.Base(path))
		}
	}
}

// Relay shows what a provider asks and passes on the answer the person
// clicks. It never answers by itself. An answer can leave Relay by one road
// only: the window calls Chats.Answer, which sends it to the session's host,
// which hands it to the provider. Every step of that road is in one listed
// place, so an answer made up anywhere else in the app fails here. What the
// core types into a session is a message and is never read as an answer.
func TestOnlyAClickInTheWindowAnswersWhatAProviderAsks(t *testing.T) {
	_, files := source(t)
	// Where a provider is handed an answer, and where an answer is put together.
	hands := map[string]int{"internal/chat/host.go": 1}
	builds := map[string]int{"internal/desktop/chats.go": 1}
	handed, built := map[string]int{}, map[string]int{}
	for name, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.CallExpr:
				if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Answer" {
					handed[name]++
				}
			case *ast.SelectorExpr:
				// The command that carries an answer is named in two places
				// besides where it is defined: where one is built and where
				// the host reads which command it was given.
				if from, ok := n.X.(*ast.Ident); ok && from.Name == "chat" && n.Sel.Name == "OpAnswer" {
					built[name]++
				}
			case *ast.BasicLit:
				// Spelled out instead of named, it would slip past the check above.
				if value, ok := text(n); ok && value == "answer" && name != "internal/chat/chat.go" {
					t.Errorf("%s spells out the answer command. Only chat.OpAnswer names it", name)
				}
			}
			return true
		})
	}
	for name, count := range handed {
		if hands[name] != count {
			t.Errorf("%s hands a provider an answer in %d places, and %d are listed. Only the host may, with what the window sent", name, count, hands[name])
		}
	}
	for name, count := range built {
		if builds[name] != count {
			t.Errorf("%s builds an answer in %d places, and %d are listed. Only Chats.Answer may, from what the person clicked", name, count, builds[name])
		}
	}
	for name, count := range hands {
		if handed[name] != count {
			t.Errorf("%s is listed as handing over an answer in %d places and does so in %d. Bring the list up to date", name, count, handed[name])
		}
	}
	for name, count := range builds {
		if built[name] != count {
			t.Errorf("%s is listed as building an answer in %d places and does so in %d. Bring the list up to date", name, count, built[name])
		}
	}

	// In the host, a command comes from a listener's own line and from
	// nowhere else: Do is called once, on what the window sent.
	calls := 0
	ast.Inspect(files["internal/chat/host.go"], func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Do" {
				calls++
			}
		}
		return true
	})
	if calls != 1 {
		t.Errorf("the host carries out commands from %d places, want only the one that reads a listener's line", calls)
	}
	for name, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok && name != "internal/chat/host.go" {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Do" {
					if from, ok := sel.X.(*ast.Ident); ok && (from.Name == "host" || from.Name == "one" || from.Name == "h") {
						t.Errorf("%s carries out a command on a host. Only a listener's own line may", name)
					}
				}
			}
			return true
		})
	}

	// Only the app's own program is let in to follow a conversation or act in it.
	run, err := os.ReadFile(filepath.Join(root, "internal", "chat", "run.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"PeerProgram(conn)", "from == app", `app == ""`} {
		if !strings.Contains(string(run), part) {
			t.Errorf("the host no longer checks who connects to it: %q is gone from internal/chat/run.go", part)
		}
	}

	// In the window, an answer is sent from the card that shows the ask, and nowhere else.
	window, err := filepath.Glob(filepath.Join(root, "frontend", "src", "*.ts*"))
	if err != nil || len(window) < 10 {
		t.Fatalf("the window's source: %d files, %v", len(window), err)
	}
	for _, path := range window {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "Chats.Answer(") && filepath.Base(path) != "ChatAsk.tsx" {
			t.Errorf("%s sends an answer to a provider. Only the ask's own card may, when the person clicks", filepath.Base(path))
		}
	}
}

// A provider's own command runs only when the person picks it. It leaves
// Relay by one road, as an answer does: the window calls Chats.Slash or Chats.SetGoal, which
// sends it to the session's host, which hands it to the provider. A message
// is never run as a command, whoever sent it: not one the person typed, and
// not one Relay sends by itself, such as a handoff's text.
func TestAProvidersCommandRunsOnlyWhenThePersonPicksIt(t *testing.T) {
	_, files := source(t)
	hands := map[string]int{"internal/chat/host.go": 1}
	builds := map[string]int{"internal/desktop/chats.go": 2} // Slash and the checked /goal command.
	handed, built := map[string]int{}, map[string]int{}
	for name, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.CallExpr:
				if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Slash" {
					handed[name]++
				}
			case *ast.SelectorExpr:
				if from, ok := n.X.(*ast.Ident); ok && from.Name == "chat" && n.Sel.Name == "OpSlash" {
					built[name]++
				}
			case *ast.BasicLit:
				if value, ok := text(n); ok && value == "slash" && name != "internal/chat/chat.go" {
					t.Errorf("%s spells out the command operation. Only chat.OpSlash names it", name)
				}
			}
			return true
		})
	}
	for _, check := range []struct {
		what         string
		found, known map[string]int
	}{{"hands a provider a command", handed, hands}, {"builds a command", built, builds}} {
		for name, count := range check.found {
			if check.known[name] != count {
				t.Errorf("%s %s in %d places, and %d are listed. Only the window's own call may reach a provider's commands", name, check.what, count, check.known[name])
			}
		}
		for name, count := range check.known {
			if check.found[name] != count {
				t.Errorf("%s is listed as one that %s in %d places and does so in %d. Bring the list up to date", name, check.what, count, check.found[name])
			}
		}
	}

	// What the core types into a session is handed over as a message, and
	// the part of the host that takes it in knows of no other kind.
	for _, name := range []string{"internal/chat/run.go", "internal/chat/typed.go"} {
		ast.Inspect(files[name], func(node ast.Node) bool {
			if id, ok := node.(*ast.Ident); ok && (id.Name == "Slash" || id.Name == "OpSlash" || id.Name == "Answer" || id.Name == "OpAnswer") {
				t.Errorf("%s names %s. What is typed into a session is only ever a message", name, id.Name)
			}
			return true
		})
	}

	// Only the composer and explicit background task buttons invoke commands.
	window, err := filepath.Glob(filepath.Join(root, "frontend", "src", "*.ts*"))
	if err != nil || len(window) < 10 {
		t.Fatalf("the window's source: %d files, %v", len(window), err)
	}
	for _, path := range window {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		src := string(data)
		if strings.Contains(src, "Chats.SetGoal(") && filepath.Base(path) != "Composer.tsx" {
			t.Errorf("%s asks for a goal check outside the composer", filepath.Base(path))
		}
		count := strings.Count(src, "Chats.Slash(")
		switch filepath.Base(path) {
		case "Composer.tsx":
		case "ChatItems.tsx":
			if count != 1 || !strings.Contains(src, `CARD_COMMANDS.has(action.command)`) || !strings.Contains(src, `Chats.Slash(view, action.command, action.args ?? "")`) {
				t.Error("a chat item may only send an allowlisted card management command on an explicit button click")
			}
		default:
			if count != 0 {
				t.Errorf("%s sends a provider a command outside the composer or task controls", filepath.Base(path))
			}
		}
	}
}

// A shell command runs only when the person types one after "!" in the
// message box, as in the providers' own terminals. It leaves Relay by one
// road: the window calls Chats.Shell, which sends it to the session's host,
// which hands it to the provider's driver. A message is never run as a
// command, whoever sent it and whatever it starts with, and nothing a
// provider writes reaches the place that runs one.
func TestAShellCommandRunsOnlyWhenThePersonTypesIt(t *testing.T) {
	_, files := source(t)
	handed, built, run := map[string]int{}, map[string]int{}, map[string]int{}
	for name, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				from, _ := sel.X.(*ast.Ident)
				switch {
				case from != nil && from.Name == "chat" && (sel.Sel.Name == "Shell" || sel.Sel.Name == "ShellStep"):
					run[name]++
				case sel.Sel.Name == "Shell":
					handed[name]++
				}
			case *ast.SelectorExpr:
				if from, ok := n.X.(*ast.Ident); ok && from.Name == "chat" && n.Sel.Name == "OpShell" {
					built[name]++
				}
			}
			return true
		})
	}
	for _, check := range []struct {
		what         string
		found, known map[string]int
	}{
		{"hands a provider's driver a shell command", handed, map[string]int{"internal/chat/host.go": 1}},
		{"builds a shell command", built, map[string]int{"internal/desktop/chats.go": 1}},
		// Claude Code and agy have no request for it, so their drivers run
		// what the host handed them. Codex runs its own.
		{"runs a shell command", run, map[string]int{"internal/providers/claude/shell.go": 1, "internal/providers/antigravity/shell.go": 1}},
	} {
		for name, count := range check.found {
			if check.known[name] != count {
				t.Errorf("%s %s in %d places, and %d are listed. Only what the person typed after ! may be run", name, check.what, count, check.known[name])
			}
		}
		for name, count := range check.known {
			if check.found[name] != count {
				t.Errorf("%s is listed as one that %s in %d places and does so in %d. Bring the list up to date", name, check.what, count, check.found[name])
			}
		}
	}
	// What the core types into a session is handed over as a message.
	for _, name := range []string{"internal/chat/run.go", "internal/chat/typed.go"} {
		ast.Inspect(files[name], func(node ast.Node) bool {
			if id, ok := node.(*ast.Ident); ok && (id.Name == "Shell" || id.Name == "ShellStep" || id.Name == "OpShell") {
				t.Errorf("%s names %s. What is typed into a session is only ever a message", name, id.Name)
			}
			return true
		})
	}
	window, err := filepath.Glob(filepath.Join(root, "frontend", "src", "*.ts*"))
	if err != nil || len(window) < 10 {
		t.Fatalf("the window's source: %d files, %v", len(window), err)
	}
	for _, path := range window {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "Chats.Shell(") && filepath.Base(path) != "Composer.tsx" {
			t.Errorf("%s runs a shell command. Only the message box may, with what the person typed", filepath.Base(path))
		}
	}
}

// A provider's program that runs hidden is given a key for one reason only:
// the person clicked something. A click leaves the window by one road,
// Chats.Press, and only the stage hands it to the desk that presses keys. A
// delegated worker or an unattended session gets no hidden program at all.
func TestAHiddenProgramIsGivenAKeyOnlyByAClick(t *testing.T) {
	_, files := source(t)
	pressed, built, staged := map[string]int{}, map[string]int{}, map[string]int{}
	for name, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.CallExpr:
				if sel, ok := n.Fun.(*ast.SelectorExpr); ok {
					if from, ok := sel.X.(*ast.SelectorExpr); ok && from.Sel.Name == "desk" && slices.Contains([]string{"Pick", "Turn", "Key", "Write", "Run"}, sel.Sel.Name) {
						pressed[name]++
					}
				}
			case *ast.CompositeLit:
				if sel, ok := n.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Stage" {
					if from, ok := sel.X.(*ast.Ident); ok && from.Name == "backstage" {
						staged[name]++
					}
				}
			case *ast.SelectorExpr:
				if from, ok := n.X.(*ast.Ident); ok && from.Name == "chat" && n.Sel.Name == "OpPress" {
					built[name]++
				}
			}
			return true
		})
	}
	for _, check := range []struct {
		what         string
		found, known map[string]int
	}{
		{"presses keys in a hidden program", pressed, map[string]int{"internal/backstage/backstage.go": 5}},
		{"builds a click on a command screen", built, map[string]int{"internal/desktop/chats.go": 1}},
		{"runs a provider's program hidden", staged, map[string]int{"internal/providers/codex/terminal.go": 1, "internal/providers/claude/terminal.go": 2, "internal/providers/antigravity/terminal.go": 1}},
	} {
		if !maps.Equal(check.found, check.known) {
			t.Errorf("%s: found in %v, and %v are listed", check.what, check.found, check.known)
		}
	}
	window, err := filepath.Glob(filepath.Join(root, "frontend", "src", "*.ts*"))
	if err != nil || len(window) < 10 {
		t.Fatalf("the window's source: %d files, %v", len(window), err)
	}
	for _, path := range window {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "Chats.Press(") && filepath.Base(path) != "Panel.tsx" {
			t.Errorf("%s clicks in a command screen. Only the panel that draws it may", filepath.Base(path))
		}
	}
}

// Claude Code is started hidden to dictate as well. It listens only while the
// person has dictation on, which the window alone starts. The one key it is
// given is Space, so what it heard can never be sent from there.
func TestDictationPressesNothingButSpaceAndOnlyTheWindowStartsIt(t *testing.T) {
	_, files := source(t)
	pressed, listened := map[string]int{}, map[string]int{}
	for name, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if from, ok := sel.X.(*ast.Ident); ok && from.Name == "term" && sel.Sel.Name == "Press" {
					pressed[name]++
					if key, ok := n.Args[0].(*ast.BasicLit); !ok || key.Value != `" "` {
						t.Errorf("%s gives a hidden program a key that is not Space", name)
					}
				}
			case *ast.CompositeLit:
				if sel, ok := n.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Dictation" {
					listened[name]++
				}
			}
			return true
		})
	}
	if want := map[string]int{"internal/providers/claude/dictate.go": 1}; !maps.Equal(pressed, want) {
		t.Errorf("keys are given to a hidden program in %v, and %v are listed", pressed, want)
	}
	if want := map[string]int{"internal/desktop/voice_claude.go": 1}; !maps.Equal(listened, want) {
		t.Errorf("Claude Code is had to listen in %v, and %v are listed", listened, want)
	}
	window, err := filepath.Glob(filepath.Join(root, "frontend", "src", "*.ts*"))
	if err != nil || len(window) < 10 {
		t.Fatalf("the window's source: %d files, %v", len(window), err)
	}
	for _, path := range window {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "Voice.Start(") && filepath.Base(path) != "Voice.tsx" {
			t.Errorf("%s starts dictation. Only the message box's own may", filepath.Base(path))
		}
	}
}

// Only Post can use HTTP. It checks a closed list of destinations, refuses
// redirects, and limits both time and response size. A page a session made
// is read from, and answered at, this Mac's own address alone. The frontend
// still loads nothing from outside the app.
func TestRelayMakesNoNetworkCallsExceptListedServices(t *testing.T) {
	const client = "internal/integration/http.go"
	const report = "internal/crash/report.go"
	const pull = "internal/desktop/pull.go"
	const settings = "internal/desktop/settings.go"
	const reviews = "internal/desktop/reviews.go"
	// Match exact string literals, including the two links opened by a click
	// and the read-only matcher for GitHub origin URLs (not a destination).
	urls := map[string][]string{
		client: {
			"https://api.github.com/graphql",
			"https://api.anthropic.com/v1/messages",
			"https://api.openai.com/v1/chat/completions",
			"https://generativelanguage.googleapis.com/v1beta/models/gemini-3.5-flash-lite:generateContent",
			// The one GET: the latest release's version, for the update check.
			"https://api.github.com/repos/AMohamed0/relay/releases/latest",
		},
		report: {"https://github.com/AMohamed0/relay/issues/new?"},
		// Links opened by a click, and the scheme check that only lets GitHub pages open.
		settings: {"https://github.com/AMohamed0/relay/releases/latest", "https://github.com/AMohamed0/relay/releases/"},
		pull:     {"https://github.com/%s/pull/%d", "https://", `(?i)^(?:https://(?:[^/@\s]+@)?github\.com(?::443)?/|git@github\.com:|ssh://git@github\.com(?::22)?/)([a-z0-9-]+)/([a-z0-9_.-]+)/?$`},
	}
	requests, sends := 0, 0
	sockets := []string{
		"internal/notify/notify.go", "internal/terminal/client.go", "internal/terminal/events.go",
		// A session's host and the window talk over the session's own socket.
		"internal/chat/host.go", "internal/chat/run.go", "internal/chat/peer_darwin.go", "internal/chat/peer_other.go", "internal/desktop/chats.go",
		// Codex's own program, started hidden, joins its conversation over a socket of the session's own.
		"internal/providers/codex/gateway.go", "internal/providers/codex/terminal.go",
	}
	_, files := source(t)
	for name, file := range files {
		for _, spec := range file.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			switch {
			case path == "net" && slices.Contains(sockets, name):
			case path == "net/http" && name == client && spec.Name == nil:
			case path == "net/http" && name == "internal/providers/codex/gateway.go" && spec.Name == nil: // It answers on that Unix socket and asks for nothing.
			case strings.HasPrefix(path, "net") && name == reviews && spec.Name == nil: // This Mac only, which TestPagesAreReadFromThisMacAlone holds it to.
			case path == "net/url" && name == report && spec.Name == nil: // Escape the scrubbed issue fields locally.
			case path == "net/url" && name == "internal/providers/antigravity/draft.go" && spec.Name == nil: // Spell a workspace file's path as a file: link for agy. Nothing is fetched.
			case path == "net" || strings.HasPrefix(path, "net/") || path == "crypto/tls" || strings.HasPrefix(path, "golang.org/x/net"):
				t.Errorf("%s imports %s. outside the fixed HTTPS client, only local Unix sockets in %q may connect", name, path, sockets)
			}
		}
		ast.Inspect(file, func(node ast.Node) bool {
			if lit, ok := node.(*ast.BasicLit); ok {
				if value, ok := text(lit); ok && (strings.Contains(value, "https://") || strings.Contains(value, "http://")) {
					index := slices.Index(urls[name], value)
					if index < 0 {
						t.Errorf("%s contains an unlisted URL %q", name, value)
					} else {
						urls[name] = slices.Delete(urls[name], index, index+1)
					}
				}
			}
			if call, ok := node.(*ast.CallExpr); ok && name == client {
				switch {
				case selector(call, "http", "NewRequestWithContext"):
					requests++
				case selector(call, "client", "Do"):
					sends++
				case selector(call, "http", "Get", "Post", "Head", "PostForm", "NewRequest"), selector(call, "client", "Get", "Post", "Head", "PostForm"):
					t.Error("use the bounded POST request only")
				}
			}
			if !slices.Contains(sockets, name) {
				return true
			}
			if value, ok := node.(*ast.BasicLit); ok {
				if network, ok := text(value); ok && slices.Contains([]string{"tcp", "tcp4", "tcp6", "udp", "udp4", "udp6", "ip", "ip4", "ip6"}, network) {
					t.Errorf("%s names the network %q. Only Unix sockets are used", name, network)
				}
			}
			return true
		})
	}
	if requests != 1 || sends != 1 {
		t.Fatalf("want one bounded request site, got %d constructors and %d sends", requests, sends)
	}
	for name, left := range urls {
		if len(left) != 0 {
			t.Errorf("stale URL exceptions in %s: %q", name, left)
		}
	}
	window, err := filepath.Glob(filepath.Join(root, "frontend", "src", "*.ts*"))
	if err != nil || len(window) < 10 {
		t.Fatalf("the window's source: %d files, %v", len(window), err)
	}
	calls := regexp.MustCompile(`\bfetch\(|XMLHttpRequest|new WebSocket|EventSource\(|sendBeacon|https?://`)
	for _, path := range window {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if found := calls.Find(data); found != nil {
			t.Errorf("%s reaches outside the app with %q", filepath.Base(path), found)
		}
	}
}

// The page of a session's own is the one thing Relay fetches by an address it
// is given. Every request goes through one client, which connects to this
// Mac's own address and nothing else.
func TestPagesAreReadFromThisMacAlone(t *testing.T) {
	_, files := source(t)
	file := files["internal/desktop/reviews.go"]
	if file == nil {
		t.Fatal("reviews.go is gone. Move this check to where pages are read")
	}
	clients, dialers := 0, 0
	for _, decl := range file.Decls {
		fn, _ := decl.(*ast.FuncDecl)
		ast.Inspect(decl, func(node ast.Node) bool {
			sel, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			from, _ := sel.X.(*ast.Ident)
			if from == nil {
				return true
			}
			switch from.Name + "." + sel.Sel.Name {
			case "http.Client", "http.Transport":
				clients++
			case "net.Dialer":
				dialers++
			case "http.Get", "http.Post", "http.PostForm", "http.Head", "http.DefaultClient", "http.DefaultTransport", "http.ProxyFromEnvironment", "net.Dial", "net.DialTimeout", "net.Listen":
				t.Errorf("reviews.go uses %s.%s, which can reach outside this Mac", from.Name, sel.Sel.Name)
				return true
			default:
				return true
			}
			if fn == nil || fn.Name.Name != "local" {
				t.Errorf("reviews.go makes a client outside local")
			}
			return true
		})
	}
	// The type local returns, the client and its transport.
	if clients != 3 || dialers != 1 {
		t.Errorf("want one client with one dialer, got %d mentions and %d", clients, dialers)
	}
}

// A page an agent wrote is drawn in one place, in a frame with an origin of
// its own that may only run its scripts and send its forms, and Relay's page
// lets a frame go to no address. The window test has such a page try to get out.
func TestAnAgentsPageIsDrawnOnlySealed(t *testing.T) {
	index, err := os.ReadFile(filepath.Join(root, "frontend", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), `<meta http-equiv="Content-Security-Policy" content="frame-src 'none'" />`) {
		t.Error("index.html no longer keeps frames from going to an address")
	}
	window, err := filepath.Glob(filepath.Join(root, "frontend", "src", "*.ts*"))
	if err != nil || len(window) < 10 {
		t.Fatalf("the window's source: %d files, %v", len(window), err)
	}
	frames := regexp.MustCompile(`<iframe[^>]*>`)
	for _, path := range window {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(path)
		found := frames.FindAllString(string(data), -1)
		if name == "Review.tsx" {
			if len(found) != 1 || !strings.Contains(found[0], ` sandbox="allow-scripts allow-forms" `) || !strings.Contains(found[0], " srcDoc={page} ") || strings.Contains(found[0], " src=") || !strings.Contains(string(data), "= useMemo(() => sealed(") {
				t.Errorf("the frame for a page is no longer sealed: %q", found)
			}
		} else if len(found) != 0 || strings.Contains(string(data), "dangerouslySetInnerHTML") {
			t.Errorf("%s draws a page of its own", name)
		}
	}
}

// What is published holds nobody's real data: no address but a stand-in, no
// home folder but a made-up person's, and in the captured payloads only
// identifiers that were replaced with stand-ins of the same shape.
func TestNothingPublishedHoldsRealData(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	listed, err := exec.Command(git, "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Skipf("this is not a Git checkout: %v", err)
	}
	addresses := regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)
	homes := regexp.MustCompile(`/(Users|home)/([A-Za-z0-9._-]+)`)
	identifiers := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|toolu_[A-Za-z0-9]+`)
	standIns := regexp.MustCompile(`^(10000000-0000-4000-8000-\d{12}|01900000-0000-7000-8000-\d{12}|00000000-0000-4000-8000-000000000000|550e8400-e29b-41d4-a716-446655440000|toolu_01Example\d+)$`)
	checked := 0
	for _, name := range strings.Split(strings.TrimRight(string(listed), "\x00"), "\x00") {
		switch filepath.Ext(name) {
		case ".png", ".icns", ".ttf", ".sum":
			continue
		}
		if strings.HasSuffix(name, "package-lock.json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for _, address := range addresses.FindAllString(string(data), -1) {
			_, domain, _ := strings.Cut(strings.ToLower(address), "@")
			// A package name with a version, such as wails3@v3.1.0, is not an address.
			if regexp.MustCompile(`^v?\d`).MatchString(domain) {
				continue
			}
			if !slices.Contains([]string{"example.com", "example.invalid", "users.noreply.github.com"}, domain) {
				t.Errorf("%s holds the address %s. Only stand-in addresses are published", name, address)
			}
		}
		for _, home := range homes.FindAllStringSubmatch(string(data), -1) {
			if !slices.Contains([]string{"sam", "pat", "runner"}, home[2]) {
				t.Errorf("%s names the home folder %s. Examples use a made-up person's", name, home[0])
			}
		}
		if strings.HasPrefix(name, "tests/fixtures/") {
			for _, id := range identifiers.FindAllString(string(data), -1) {
				if !standIns.MatchString(id) {
					t.Errorf("%s holds the identifier %s, which is not one of the stand-ins a captured payload is given", name, id)
				}
			}
		}
	}
	if checked < 100 {
		t.Fatalf("only %d files were read, so the check would pass on nothing", checked)
	}
}
