// Command relay is Relay's small command line entry point. The app starts
// "relay host" for each session: it runs the session's provider without its
// screen and tells Relay what happens. Sessions call "relay task" to delegate
// work and to report on work they were given, "relay inbox" to read what came
// back, and "relay checkpoint" to save milestones of their work and to
// acknowledge the one that came with work they were handed. None of it needs
// the window to be open.
//
// "relay hook" does nothing. An earlier Relay learned what a session did from
// its provider's hooks, and an entry it left in a person's hooks file still
// runs this command.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/autopilot"
	"github.com/AMohamed0/relay/internal/notify"
	"github.com/AMohamed0/relay/internal/providers/antigravity"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
)

// maxPayload bounds what one command reads from standard input: a task, a
// report, or what a provider hands a hook.
const maxPayload = 8 << 20

func main() {
	if len(os.Args) == 2 && os.Args[1] == "mcp" {
		if err := serveMCP(context.Background(), os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "relay mcp:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "hook" {
		hook(os.Args[2], os.Stdin, os.Stdout)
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

// hook answers a provider that still runs the hook an earlier Relay gave it.
// It records nothing and never fails, so it can never get in the provider's
// way: what the provider hands it is read and dropped, and the provider is
// given the answer that changes nothing. Antigravity expects JSON and gets
// an empty object. Claude Code and Codex read anything printed as a
// decision, so they get nothing, and so does a provider Relay does not know.
func hook(provider string, payload io.Reader, reply io.Writer) {
	_, _ = io.Copy(io.Discard, io.LimitReader(payload, maxPayload))
	if provider == antigravity.Provider {
		fmt.Fprint(reply, antigravity.Reply)
	}
}

const usageText = `usage: relay host <provider> --executable <path> --mode <mode> [--settings <file>] [--model <name>] [--effort <level>] [--resume <conversation>]
       relay mcp
       relay task delegate --provider <name> [--write] [--model <name>] [--mode <mode>] [--title <title>] [--criteria <rubric>] [<task>]
       relay task delegate --role <feature|quick|hard|review|security> [--author <model>] [--title <title>] [--criteria <rubric>] [<task>]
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
       relay hook <provider>
Text that is left out is read from standard input, and so is one checkpoint field given as "-".
"relay hook" does nothing: it is kept for a hook an earlier Relay left in a provider's settings.`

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
	criteria := flags.String("criteria", "", "")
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
		chosenAuthor := *author
		if chosenAuthor == "" && (autopilot.Role(*role) == autopilot.Review || autopilot.Role(*role) == autopilot.Security) {
			if s, err := store.Session(ctx, parent); err == nil {
				chosenAuthor = autopilot.ModelName(s)
			}
		}
		router := &autopilot.Router{Store: store, Tasks: tasks}
		made, chosen, err := router.DelegateWith(ctx, autopilot.Delegation{
			Parent: parent, Role: autopilot.Role(*role), Text: text, Criteria: *criteria, Title: *title, Author: chosenAuthor,
		})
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
	request := task.Request{Parent: parent, Provider: *provider, Text: text, Criteria: *criteria, Writes: *writes, Model: *model, Mode: *mode, Title: *title}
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
		if err := tasks.MarkReadBy(ctx, os.Getenv("RELAY_SESSION"), id); err != nil {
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
