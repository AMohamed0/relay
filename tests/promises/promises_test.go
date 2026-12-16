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
		"internal/crash/monitor.go":               1, // Relay itself reads a private runtime crash pipe, with a bounded buffer.
		"internal/desktop/pull.go":                1, // gh reads the open PR on GitHub.com with a deadline and a fixed query.
		"internal/integration/cli.go":             1, // Opt-in, ephemeral, restricted helper in an empty folder, prompt on stdin and a deadline.
		"internal/providers/claude/chat.go":       1, // Claude Code without its screen, in a mode Relay offers, asking through Relay
		"internal/providers/antigravity/chat.go":  1, // agy acp: Antigravity without its screen, in a mode Relay offers, asking through Relay
		"internal/providers/codex/chat.go":        1, // codex app-server: Codex without its screen, in a sandbox Relay offers, asking through Relay
		"internal/providers/antigravity/usage.go": 1, // agy usage --json
		"internal/providers/codex/usage.go":       1, // codex app-server, for its limits
		"internal/repo/repo.go":                   1, // git, to look
		"internal/session/environment.go":         1, // the login shell, for its PATH
		"internal/task/task.go":                   1, // git, to make a worktree
		"internal/terminal/core.go":               2, // Herdr Core: its version, and its own commands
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

// Relay runs Git to look, and to make a worktree and branch for a worker that
// writes. It never merges, pushes or deletes. The two places that run Git are
// read for the commands they give it.
func TestRelayRunsGitOnlyToLookAndToMakeAWorktree(t *testing.T) {
	allowed := []string{"diff", "hash-object", "ls-files", "remote get-url", "rev-parse", "symbolic-ref", "worktree add"}
	_, files := source(t)
	var used []string
	// calls maps each file that runs Git to the function it runs it through.
	for name, function := range map[string]string{"internal/repo/repo.go": "run", "internal/task/task.go": "git"} {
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
				if !ok {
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

// Relay never starts a provider in a mode that removes its own checks, and
// never names a flag that would. The modes it may pass are read from the
// source, and every piece of text in the app is searched for the flags.
func TestRelayNeverRemovesAProvidersOwnChecks(t *testing.T) {
	_, files := source(t)
	lists := map[string][]string{
		"internal/providers/claude/launch.go:modes":           {"acceptEdits", "auto", "manual", "plan"},
		"internal/providers/codex/codex.go:sandboxes":         {"read-only", "workspace-write"},
		"internal/providers/antigravity/antigravity.go:modes": {"accept-edits", "auto", "plan"},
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
			t.Errorf("%s lists %q, and the modes Relay may start that provider in are %q", key, got, want)
		}
	}

	forbidden := []string{
		"dangerously", "bypasspermissions", "bypass-permissions", "danger-full-access", "dontask",
		"skip-permissions", "yolo", "--no-verify", "--force", "full-auto",
	}
	for name, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			lit, ok := node.(*ast.BasicLit)
			if !ok {
				return true
			}
			value, ok := text(lit)
			if !ok {
				return true
			}
			lower := strings.ToLower(value)
			for _, word := range forbidden {
				if strings.Contains(lower, word) {
					t.Errorf("%s holds the text %q, which names a way around a provider's checks (%s)", name, value, word)
				}
			}
			// Codex's approval policy "never" would stop it asking at all.
			if value == "never" {
				t.Errorf("%s holds the text \"never\". As Codex's approval policy it stops Codex from asking the person", name)
			}
			return true
		})
	}
	// The window is searched the same way, as plain text.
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
		for _, word := range forbidden {
			if strings.Contains(lower, word) {
				t.Errorf("%s names a way around a provider's checks (%s)", filepath.Base(path), word)
			}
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
// Relay by one road, as an answer does: the window calls Chats.Slash, which
// sends it to the session's host, which hands it to the provider. A message
// is never run as a command, whoever sent it: not one the person typed, and
// not one Relay sends by itself, such as a handoff's text.
func TestAProvidersCommandRunsOnlyWhenThePersonPicksIt(t *testing.T) {
	_, files := source(t)
	hands := map[string]int{"internal/chat/host.go": 1}
	builds := map[string]int{"internal/desktop/chats.go": 1}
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

	// In the window, a provider's command is sent from the message box alone.
	window, err := filepath.Glob(filepath.Join(root, "frontend", "src", "*.ts*"))
	if err != nil || len(window) < 10 {
		t.Fatalf("the window's source: %d files, %v", len(window), err)
	}
	for _, path := range window {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "Chats.Slash(") && filepath.Base(path) != "Composer.tsx" {
			t.Errorf("%s sends a provider a command. Only the message box may, when the person picks one", filepath.Base(path))
		}
	}
}

// Only Post can use HTTP. It checks a closed list of destinations, refuses
// redirects, and limits both time and response size. The frontend still
// loads nothing from outside the app.
func TestRelayMakesNoNetworkCallsExceptListedServices(t *testing.T) {
	const client = "internal/integration/http.go"
	const report = "internal/crash/report.go"
	const pull = "internal/desktop/pull.go"
	const settings = "internal/desktop/settings.go"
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
	}
	_, files := source(t)
	for name, file := range files {
		for _, spec := range file.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			switch {
			case path == "net" && slices.Contains(sockets, name):
			case path == "net/http" && name == client && spec.Name == nil:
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
