// Command relay is Relay's small command line entry point. Providers call
// "relay hook" to report what a session is doing, and Claude Code calls
// "relay statusline" to draw its status line, which is also how it tells of
// its subscription limits. Sessions call "relay task" to delegate work and to
// report on work they were given, "relay inbox" to read what came back, and
// "relay checkpoint" to save milestones of their work and to acknowledge the
// one that came with work they were handed. None of it needs the window to
// be open.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/autopilot"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/notify"
	"github.com/AMohamed0/relay/internal/providers/antigravity"
	"github.com/AMohamed0/relay/internal/providers/claude"
	"github.com/AMohamed0/relay/internal/providers/codex"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
)

// maxPayload bounds one hook payload. Tool output can be large, but not unbounded.
const maxPayload = 8 << 20

func main() {
	if len(os.Args) == 3 && os.Args[1] == "hook" {
		// A hook must never get in the provider's way. Whatever goes wrong, it
		// prints nothing on stdout and exits 0: stdout can be read as a
		// decision, and a failing exit code can block the agent's turn.
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := hook(ctx, os.Args[2], os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, "relay hook:", err)
		}
		fmt.Print(adapters[os.Args[2]].reply)
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "statusline" && os.Args[2] == claude.Provider {
		// Claude Code shows what this prints, and only when it exits 0. So
		// whatever goes wrong, it prints the line it can and exits 0.
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		line, err := statusline(ctx, os.Stdin, time.Now())
		if err != nil {
			fmt.Fprintln(os.Stderr, "relay statusline:", err)
		}
		fmt.Println(line)
		return
	}
	if len(os.Args) >= 3 && os.Args[1] == "host" {
		// A session's provider runs for as long as the session does.
		err := host(context.Background(), os.Args[2:])
		if errors.Is(err, errUsage) {
			fmt.Fprintln(os.Stderr, usageText)
			os.Exit(2)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "relay host:", err)
			os.Exit(1)
		}
		return
	}
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

const usageText = `usage: relay hook <provider>
       relay host <provider> --executable <path> --mode <mode> [--settings <file>] [--model <name>] [--effort <level>] [--resume <conversation>]
       relay statusline claude
       relay task delegate --provider <name> [--write] [--model <name>] [--mode <mode>] [--title <title>] [<task>]
       relay task delegate --role <feature|quick|hard|review> [--author <model>] [--title <title>] [<task>]
       relay task complete [<result>]
       relay task findings [<what must be fixed>]
       relay task block [<question>]
       relay task fail [<reason>]
       relay inbox [--json]
       relay inbox read <item>
       relay checkpoint save --next <text> [--objective <text>] [--decisions <text>] [--tests <text>]
       relay checkpoint list
       relay checkpoint show [<number>]
       relay checkpoint ack <number>
Text that is left out is read from standard input, and so is one checkpoint field given as "-".`

// errUsage means the command line was not one relay knows.
var errUsage = errors.New("usage")

// run carries out one task, inbox or checkpoint command and returns the exit code.
// Success is printed only once the change is committed, so a caller that saw
// it can rely on it. A worker that did not see its report acknowledged can
// send it again: a repeat changes nothing.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	err := errUsage
	switch {
	case len(args) >= 2 && args[0] == "task" && args[1] == "delegate":
		// Making a worktree of a large repository takes a while.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		err = delegate(ctx, args[2:], stdin, stdout)
	case len(args) >= 2 && args[0] == "task":
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err = report(ctx, args[1], args[2:], stdin, stdout)
	case len(args) >= 1 && args[0] == "inbox":
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err = inbox(ctx, args[1:], stdout)
	case len(args) >= 2 && args[0] == "checkpoint":
		// Saving reads Git, which takes a while in a large repository.
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err = checkpoint(ctx, args[1], args[2:], stdin, stdout)
	}
	if errors.Is(err, errUsage) {
		fmt.Fprintln(stderr, usageText)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "relay:", err)
		return 1
	}
	return 0
}

// delegate hands a task from the session it is called in to a new worker.
// RELAY_SESSION names that session and RELAY_SOCKET the core, as Relay set
// them when it started the session.
func delegate(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := flag.NewFlagSet("delegate", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	provider := flags.String("provider", "", "")
	writes := flags.Bool("write", false, "")
	model := flags.String("model", "", "")
	mode := flags.String("mode", "", "")
	title := flags.String("title", "", "")
	role := flags.String("role", "", "")
	author := flags.String("author", "", "")
	// The work goes to a provider the session names, or to whichever model
	// the workspace's routing lists for a kind of work. Never both.
	if err := flags.Parse(args); err != nil || (*provider == "") == (*role == "") {
		return errUsage
	}
	parent, socket := os.Getenv("RELAY_SESSION"), os.Getenv("RELAY_SOCKET")
	if parent == "" || socket == "" {
		return errors.New("delegate from inside a session Relay started: RELAY_SESSION and RELAY_SOCKET are not set here")
	}
	text, err := words(flags.Args(), stdin)
	if err != nil {
		return err
	}
	database, err := storage.DefaultPath()
	if err != nil {
		return err
	}
	// The worker reports with this same program.
	reporter, err := os.Executable()
	if err != nil {
		return err
	}
	if reporter, err = filepath.EvalSymlinks(reporter); err != nil {
		return err
	}
	store, err := storage.Open(ctx, database)
	if err != nil {
		return err
	}
	defer store.Close()
	// The session this runs in was given the person's PATH. The worker gets it too.
	path := os.Getenv("PATH")
	// The worker tells the same app as the session this runs in.
	tasks := &task.Tasks{Store: store, Launcher: &session.Launcher{
		Store: store, Socket: socket, Reporter: reporter, Database: database, Support: filepath.Dir(database),
		Notify:     os.Getenv("RELAY_NOTIFY"),
		App:        os.Getenv("RELAY_APP"),
		ChatsDir:   os.Getenv("RELAY_CHATS"),
		Env:        map[string]string{"PATH": path},
		Executable: func(name string) (string, error) { return session.Find(path, name) },
	}}
	if *role != "" {
		router := &autopilot.Router{Store: store, Tasks: tasks}
		made, chosen, err := router.Delegate(ctx, parent, autopilot.Role(*role), text, *title, *author)
		notify.Send(os.Getenv("RELAY_NOTIFY"), notify.Inbox)
		if errors.Is(err, autopilot.ErrOff) {
			return errors.New("this workspace asks before each delegation: name the provider with --provider, or ask the person to switch Autopilot on")
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Delegated task %s to %s. Its report will arrive in the inbox: there is no need to wait for it or to check on it.\n", made.ID, chosen.Name)
		return nil
	}
	request := task.Request{Parent: parent, Provider: *provider, Text: text, Writes: *writes, Model: *model, Mode: *mode, Title: *title}
	asks, err := asksFirst(ctx, store, parent)
	if err != nil {
		return err
	}
	if asks {
		// The workspace asks the person before each delegation. Nothing starts yet.
		if _, err := tasks.Propose(ctx, request); err != nil {
			return err
		}
		notify.Send(os.Getenv("RELAY_NOTIFY"), notify.Inbox)
		fmt.Fprintln(stdout, "Asked the person to approve this delegation. It starts when they say yes in Relay, and its report then arrives in the inbox: there is no need to wait for it or to check on it.")
		return nil
	}
	made, err := tasks.Delegate(ctx, request)
	// A task is stored before its worker starts, so even a start that failed
	// can have left something for the window to show.
	notify.Send(os.Getenv("RELAY_NOTIFY"), notify.Inbox)
	if err != nil {
		return err
	}
	// This started without asking, because Autopilot is on. The log is where the person sees it.
	name, _, _ := strings.Cut(made.Text, "\n")
	if *title != "" {
		name = *title
	}
	step := storage.Step{Workspace: made.Workspace, Kind: "delegation", Text: fmt.Sprintf("%q went to %s, as its session asked", name, made.Provider), At: time.Now()}
	if err := store.LogStep(ctx, step); err != nil {
		fmt.Fprintln(os.Stderr, "relay task delegate: the step was not logged:", err)
	}
	fmt.Fprintf(stdout, "Delegated task %s to %s. Its report will arrive in the inbox: there is no need to wait for it or to check on it.\n", made.ID, made.Provider)
	return nil
}

// report takes in what a worker says about its task: complete, findings,
// block or fail. Findings is a review's result when something must be fixed. The worker is known by RELAY_SESSION and by the task and attempt it
// was started with, RELAY_TASK and RELAY_ATTEMPT. A session without them was
// not started for a task and has nothing to report on.
func report(ctx context.Context, verb string, args []string, stdin io.Reader, stdout io.Writer) error {
	// The store is opened only once the command is known to be sound, so a
	// mistyped one leaves no database behind.
	tasks := &task.Tasks{}
	take, ok := map[string]func(context.Context, task.Worker, string) (storage.InboxItem, bool, error){
		"complete": tasks.Complete, "findings": tasks.Findings, "block": tasks.Block, "fail": tasks.Fail,
	}[verb]
	if !ok {
		return errUsage
	}
	worker := task.Worker{Session: os.Getenv("RELAY_SESSION"), Task: os.Getenv("RELAY_TASK"), Attempt: os.Getenv("RELAY_ATTEMPT")}
	if worker.Session == "" || worker.Task == "" || worker.Attempt == "" {
		return errors.New("this session was not started for a task, so it has nothing to report on: RELAY_SESSION, RELAY_TASK and RELAY_ATTEMPT are not all set here")
	}
	text, err := words(args, stdin)
	if err != nil {
		return err
	}
	store, err := open(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	tasks.Store = store
	taken, stored, err := take(ctx, worker, text)
	if errors.Is(err, storage.ErrStale) {
		return fmt.Errorf("%w: this report was not recorded, and this session should stop working on the task", err)
	}
	if err != nil {
		return err
	}
	if !stored {
		fmt.Fprintf(stdout, "Task %s already has this %s. Nothing changed.\n", taken.Task, taken.Kind)
		return nil
	}
	// Tell the app, if it is open, so the Inbox shows this at once.
	notify.Send(os.Getenv("RELAY_NOTIFY"), notify.Inbox)
	fmt.Fprintf(stdout, "Recorded the %s for task %s.\n", taken.Kind, taken.Task)
	return nil
}

// words returns the text of a task or a report: the arguments, or standard
// input when there are none.
func words(args []string, stdin io.Reader) (string, error) {
	if len(args) > 0 {
		return strings.Join(args, " "), nil
	}
	text, err := io.ReadAll(io.LimitReader(stdin, maxPayload+1))
	if err != nil {
		return "", err
	}
	if len(text) > maxPayload {
		return "", errors.New("the text is too large")
	}
	return string(text), nil
}

// item is one inbox item as "relay inbox --json" prints it.
type item struct {
	ID      int64  `json:"id"`
	Task    string `json:"task"`
	Attempt string `json:"attempt"`
	// Kind is result, findings, question or failure.
	Kind string `json:"kind"`
	Text string `json:"text"`
	// CreatedMs is when the report came in, in milliseconds since 1970.
	CreatedMs int64 `json:"createdMs"`
	Read      bool  `json:"read"`
}

// inbox lists the reports that came back, or marks one as read. Inside a
// session it lists what that session delegated. Outside one it lists
// everything.
func inbox(ctx context.Context, args []string, stdout io.Writer) error {
	asJSON := len(args) == 1 && args[0] == "--json"
	marking := len(args) == 2 && args[0] == "read"
	if len(args) > 0 && !asJSON && !marking {
		return errUsage
	}
	var id int64
	if marking {
		var err error
		if id, err = strconv.ParseInt(args[1], 10, 64); err != nil {
			return errUsage
		}
	}
	store, err := open(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	tasks := &task.Tasks{Store: store}
	if marking {
		if err := tasks.MarkRead(ctx, id); err != nil {
			return err
		}
		notify.Send(os.Getenv("RELAY_NOTIFY"), notify.Inbox)
		fmt.Fprintf(stdout, "Marked item %d as read.\n", id)
		return nil
	}
	reports, err := tasks.Inbox(ctx, os.Getenv("RELAY_SESSION"))
	if err != nil {
		return err
	}
	if asJSON {
		items := make([]item, 0, len(reports))
		for _, r := range reports {
			items = append(items, item{
				ID: r.ID, Task: r.Task, Attempt: r.Attempt, Kind: string(r.Kind), Text: r.Text,
				CreatedMs: r.Created.UnixMilli(), Read: !r.Read.IsZero(),
			})
		}
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(items)
	}
	if len(reports) == 0 {
		fmt.Fprintln(stdout, "The inbox is empty.")
	}
	for _, r := range reports {
		state := "unread"
		if !r.Read.IsZero() {
			state = "read"
		}
		fmt.Fprintf(stdout, "#%d %s for task %s (%s)\n%s\n\n", r.ID, r.Kind, r.Task, state, r.Text)
	}
	return nil
}

// asksFirst reports whether a session's workspace asks the person before
// each delegation, which every workspace does until Autopilot is switched on.
func asksFirst(ctx context.Context, store *storage.Store, parent string) (bool, error) {
	session, err := store.Session(ctx, parent)
	if err != nil {
		return false, err
	}
	workspace, err := store.Workspace(ctx, session.Workspace)
	if err != nil {
		return false, err
	}
	return !workspace.Autopilot, nil
}

// open opens Relay's database where the session was told it is.
func open(ctx context.Context) (*storage.Store, error) {
	path, err := storage.DefaultPath()
	if err != nil {
		return nil, err
	}
	return storage.Open(ctx, path)
}

// adapter is how one provider's hooks are read and answered.
type adapter struct {
	parse func([]byte) (events.Event, error)
	// reply is printed on stdout after every hook. Claude Code and Codex read
	// stdout as a decision, so they get nothing. Antigravity expects JSON,
	// and gets an empty object, which changes nothing.
	reply string
}

var adapters = map[string]adapter{
	claude.Provider:      {parse: claude.Parse},
	codex.Provider:       {parse: codex.Parse},
	antigravity.Provider: {parse: antigravity.Parse, reply: antigravity.Reply},
}

// hook stores one report from a provider. RELAY_SESSION, set when Relay
// starts the session, ties the provider's conversation to Relay's session.
// Without it the session is not Relay's, and the hook does nothing: a hook
// installed for every session of a provider must stay out of the others.
func hook(ctx context.Context, provider string, input io.Reader) error {
	known, ok := adapters[provider]
	if !ok {
		return fmt.Errorf("unknown provider %q", provider)
	}
	session := os.Getenv("RELAY_SESSION")
	if session == "" {
		return nil
	}
	parse := known.parse
	payload, err := io.ReadAll(io.LimitReader(input, maxPayload+1))
	if err != nil {
		return err
	}
	if len(payload) > maxPayload {
		return errors.New("payload too large")
	}
	event, err := parse(payload)
	if errors.Is(err, events.ErrIgnored) {
		return nil
	}
	if err != nil {
		return err
	}
	if !events.SafeID(event.Session) {
		// Stored, it would be given to the provider's program when the session is resumed.
		return events.ErrUnsafeID
	}
	store, err := open(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	stored, err := store.Record(ctx, session, event, time.Now())
	if err == nil && stored {
		// Tell the app, if it is open, so the window shows this at once.
		notify.Send(os.Getenv("RELAY_NOTIFY"), session)
	}
	return err
}

// statusline answers Claude Code's request for a status line, and stores the
// subscription limits that came with the request. Claude Code asks again
// after every message, so the limits stay current while the session is in use.
//
// Relay's settings take the place of the person's own status line in the
// sessions it starts. So that nothing of theirs is lost, their own status
// line command is run with the same request and its line is the one shown.
// Without one, the line is the name of the model.
//
// Like a hook, it stores nothing without RELAY_SESSION: the session is then
// not one Relay started.
func statusline(ctx context.Context, input io.Reader, now time.Time) (string, error) {
	payload, err := io.ReadAll(io.LimitReader(input, maxPayload+1))
	if err != nil {
		return "", err
	}
	if len(payload) > maxPayload {
		return "", errors.New("payload too large")
	}
	model, err := record(ctx, payload, now)
	if own, ok := ownStatusLine(ctx, payload); ok {
		return own, err
	}
	return model, err
}

// ownStatusLine runs the status line command from the person's own Claude
// Code settings and returns what it printed. It reports false when they have
// none, or when theirs failed or printed nothing.
func ownStatusLine(ctx context.Context, payload []byte) (string, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	raw, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		return "", false
	}
	var settings struct {
		StatusLine struct {
			Type    string `json:"type"`
			Command string `json:"command"`
		} `json:"statusLine"`
	}
	// A status line that is itself Relay's would call this command for ever.
	if json.Unmarshal(raw, &settings) != nil || settings.StatusLine.Type != "command" ||
		settings.StatusLine.Command == "" || strings.Contains(settings.StatusLine.Command, " statusline "+claude.Provider) {
		return "", false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", settings.StatusLine.Command)
	cmd.Stdin = bytes.NewReader(payload)
	out, err := cmd.Output()
	line := strings.TrimRight(string(out), "\n")
	if err != nil || strings.TrimSpace(line) == "" {
		return "", false
	}
	return line, true
}

// record stores the limits in a status line request and returns the name of
// the model it was for.
func record(ctx context.Context, payload []byte, now time.Time) (string, error) {
	status, err := claude.ParseStatusLine(payload, now)
	if err != nil || len(status.Readings) == 0 || os.Getenv("RELAY_SESSION") == "" {
		return status.Model, err
	}
	path, err := storage.DefaultPath()
	if err != nil {
		return status.Model, err
	}
	store, err := storage.Open(ctx, path)
	if err != nil {
		return status.Model, err
	}
	defer store.Close()
	// Limits are acted on, so they are taken only from a Claude Code session
	// Relay started that is still open. Another provider's session, or a
	// name that is no session at all, has no say in Claude Code's limits.
	if from, err := store.Session(ctx, os.Getenv("RELAY_SESSION")); errors.Is(err, storage.ErrNotFound) || (err == nil && (from.Provider != claude.Provider || !from.Ended.IsZero())) {
		return status.Model, nil
	} else if err != nil {
		return status.Model, err
	}
	if err := store.RecordUsage(ctx, status.Readings, now); err != nil {
		return status.Model, err
	}
	// Tell the app, if it is open, so the window shows the limits at once.
	notify.Send(os.Getenv("RELAY_NOTIFY"), notify.Usage)
	return status.Model, nil
}
