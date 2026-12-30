// Package chat is a provider's conversation as Relay's window draws it.
//
// Each provider has a way to run without its own screen and say what happens
// as structured messages. A Driver turns one provider's messages into the
// items here, and a Host keeps the conversation for as long as the provider
// runs and shows it to whoever asks. The rest of Relay never depends on one
// provider's wording.
package chat

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/screen"
	"github.com/AMohamed0/relay/internal/usage"
)

// Kinds of item.
const (
	// KindUser is a message from the person, or one Relay sent for them.
	KindUser = "user"
	// KindText is what the provider says.
	KindText = "text"
	// KindThinking is the provider's summary of its reasoning.
	KindThinking = "thinking"
	// KindTool is one step the provider takes: a command, an edit, a search.
	KindTool = "tool"
	// KindAsk is the provider waiting for the person: an approval or a question.
	KindAsk = "ask"
	// KindNotice is something the person should know that nobody said: an
	// error, a turn that was stopped.
	KindNotice = "notice"
	// KindCard is what one of the provider's own commands reports, laid out
	// as the panel its terminal shows: a status, the context in use, a list.
	KindCard = "card"
)

// Action is one explicit button a card offers the person to click, such as
// stopping a task, reconnecting an MCP server, or toggling a plugin.
type Action struct {
	Label   string `json:"label"`
	Command string `json:"command"`
	Args    string `json:"args,omitempty"`
	Warn    bool   `json:"warn,omitempty"`
}

// Card is a provider's report in labelled rows, in the provider's own words.
type Card struct {
	Title string `json:"title"`
	// Lead is the line under the title, when the panel has one.
	Lead string `json:"lead,omitempty"`
	// Body is text the panel shows in full, written in Markdown, such as
	// the answer to a side question.
	Body string `json:"body,omitempty"`
	// Lines is text the provider's own program laid out itself. It is shown
	// as it is, in even columns.
	Lines    []screen.Line `json:"lines,omitempty"`
	Actions  []Action      `json:"actions,omitempty"`
	Sections []Section     `json:"sections"`
}

// Section is one group of a card's rows. Its title may be empty.
type Section struct {
	Title string `json:"title,omitempty"`
	Rows  []Row  `json:"rows"`
}

// Row is one line of a card: what it is, its value, and anything said beside it.
type Row struct {
	TaskID     string   `json:"taskId,omitempty"`
	TaskOutput bool     `json:"taskOutput,omitempty"`
	Actions    []Action `json:"actions,omitempty"`
	Label      string   `json:"label"`
	Value      string   `json:"value,omitempty"`
	Note       string   `json:"note,omitempty"`
	// Warn marks a row that tells of something wrong, such as a server that failed.
	Warn bool `json:"warn,omitempty"`
}

// Item is one entry of a conversation. Items keep the order they first
// appeared in, and a later Item with the same ID takes the earlier one's place.
type Item struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Text is the message, the thinking or the notice.
	Text string `json:"text"`
	// Done is false while the provider is still writing or running the item.
	Done bool `json:"done"`
	// Parent is the tool item of the helper this item belongs to, when the
	// provider started a helper of its own for part of the work.
	Parent string `json:"parent,omitempty"`
	// Warn marks a notice of something that went wrong. A notice without it
	// is news, such as a turn the person stopped.
	Warn bool  `json:"warn,omitempty"`
	Tool *Tool `json:"tool,omitempty"`
	Ask  *Ask  `json:"ask,omitempty"`
	Card *Card `json:"card,omitempty"`
	// Tasks is the provider's list of what it means to do, when a step sets
	// or updates one: its todos, or the steps of its plan.
	Tasks []Task `json:"tasks,omitempty"`
	// AtMs is when the item began, in milliseconds since 1970. TookMs is
	// how long thinking took, once it is done.
	AtMs   int64 `json:"atMs"`
	TookMs int64 `json:"tookMs,omitempty"`
}

// Tool statuses.
const (
	ToolRunning = "running"
	ToolOK      = "ok"
	ToolFailed  = "failed"
	ToolDenied  = "denied"
)

// Tool is one step the provider takes.
type Tool struct {
	// Verb says what kind of step it is, in the past tense: Ran, Edited,
	// Wrote, Read, Searched, Fetched, Delegated or Used.
	Verb string `json:"verb"`
	// Title is the command, the file or the tool's name.
	Title string `json:"title"`
	// Output is what the step printed or returned, cut to a size the window
	// can show.
	Output string `json:"output"`
	// Diff is the change an edit makes, one line each, starting with "+",
	// "-" or a space.
	Diff    string `json:"diff"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Status  string `json:"status"`
	// Subagent and media metadata reported alongside a step.
	AgentType string   `json:"agentType,omitempty"`
	Progress  string   `json:"progress,omitempty"`
	Tokens    int64    `json:"tokens,omitempty"`
	ToolsUsed int      `json:"toolsUsed,omitempty"`
	Images    []string `json:"images,omitempty"`
}

// External names what the step runs that reaches beyond this Mac, such as
// "git push", or is empty when it runs nothing of the kind.
func (t Tool) External() string {
	if t.Verb != "Ran" {
		return ""
	}
	return events.External(t.Title)
}

// Equal reports whether two tool snapshots are identical.
func (t Tool) Equal(other Tool) bool {
	return t.Verb == other.Verb &&
		t.Title == other.Title &&
		t.Output == other.Output &&
		t.Diff == other.Diff &&
		t.Added == other.Added &&
		t.Removed == other.Removed &&
		t.Status == other.Status &&
		t.AgentType == other.AgentType &&
		t.Progress == other.Progress &&
		t.Tokens == other.Tokens &&
		t.ToolsUsed == other.ToolsUsed &&
		slices.Equal(t.Images, other.Images)
}

// States of a task in a provider's list.
const (
	TaskPending = "pending"
	TaskActive  = "active"
	TaskDone    = "done"
)

// Task is one line of a provider's list of what it means to do.
type Task struct {
	Text  string `json:"text"`
	State string `json:"state"`
}

// Kinds of ask.
const (
	AskPermission = "permission"
	AskQuestion   = "question"
)

// Ask is the provider waiting for the person.
type Ask struct {
	Kind string `json:"kind"`
	// Title says what is asked, and Detail what it is about: the command, the
	// file, the plan.
	Title  string `json:"title"`
	Detail string `json:"detail"`
	// Heading is the provider's own title for the prompt, such as "Bash
	// command", and Note what it says about the request and why it asks.
	Heading string `json:"heading,omitempty"`
	Note    string `json:"note,omitempty"`
	// Diff is the change asked about, when the prompt is about an edit.
	Diff string `json:"diff,omitempty"`
	// Prompt is the question itself, as the provider's terminal words it.
	Prompt string `json:"prompt,omitempty"`
	// Reason invites what the person may write with their answer, in the
	// terminal's words. Empty means the prompt takes no writing.
	Reason string `json:"reason,omitempty"`
	// Options are the answers to an approval, in the provider's own order.
	Options []Option `json:"options"`
	// Questions are what a question asks. An approval has none.
	Questions []Question `json:"questions"`
	// Answer is what the person chose, once they have. Empty means the
	// provider is still waiting.
	Answer string `json:"answer"`
}

// Styles of option. They say how the window draws a choice, never what it does.
const (
	StyleAllow  = "allow"
	StyleAlways = "always"
	StyleDeny   = "deny"
)

// Option is one answer the person can give.
type Option struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Hint  string `json:"hint,omitempty"`
	Style string `json:"style,omitempty"`
	// Default marks the answer Enter gives.
	Default bool `json:"default,omitempty"`
	// Key is the letter the provider's terminal gives the answer, when it gives one.
	Key string `json:"key,omitempty"`
}

// Question is one thing a provider asks the person to choose or say.
type Question struct {
	ID      string   `json:"id"`
	Header  string   `json:"header"`
	Text    string   `json:"text"`
	Options []Option `json:"options"`
	// Many means more than one option may be picked.
	Many bool `json:"many"`
}

// Statuses are the words Relay's core knows a program by.
const (
	StatusIdle    = "idle"
	StatusWorking = "working"
	StatusDone    = "done"
	StatusBlocked = "blocked"
	StatusError   = "error"
)

// State is what the provider is doing right now.
type State struct {
	// Status is idle, working, done, blocked or error. Empty means the
	// provider is still starting.
	Status string `json:"status"`
	// Kind says what a blocked provider waits for: permission, question or auth.
	Kind    string `json:"kind"`
	Message string `json:"message"`
	// SinceMs is when the provider last began working.
	SinceMs int64 `json:"sinceMs"`
	// Background means the turn is done and something it started still runs,
	// such as a subagent or a shell. The provider takes a message as it does
	// after any turn, but the session has not finished.
	Background bool `json:"background,omitempty"`
}

// SlashCommand is advertised by a running provider. Names omit the leading slash.
// Argument is a hint for free text. Choices are values for a picker.
type SlashCommand struct {
	Name        string   `json:"name"`
	Category    string   `json:"category,omitempty"`
	Description string   `json:"description"`
	Argument    string   `json:"argument"`
	Current     string   `json:"current,omitempty"`
	Choices     []Choice `json:"choices,omitempty"`
}

type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Publish replaces the commands offered to the window. A sink that only
// records the conversation has no need for them.
func Publish(to Sink, commands []SlashCommand) {
	if listener, ok := to.(interface{ Commands([]SlashCommand) }); ok {
		listener.Commands(commands)
	}
}

// Modes is how much the provider may do without asking, in the words of its
// own terminal, and what the person can change that to.
type Modes struct {
	// Current is the ID of the mode the provider is in.
	Current string `json:"current"`
	// Options are the modes the person can pick, in the order the provider's
	// terminal lists them.
	Options []Mode `json:"options"`
	// Cycle are the modes Shift+Tab steps through, in order. Empty means the
	// provider's terminal has no such key.
	Cycle []string `json:"cycle,omitempty"`
	// Key is how the terminal names the key beside what it steps through,
	// such as "(shift+tab to cycle)". Empty where the hints say it themselves.
	Key string `json:"key,omitempty"`
	// At is where in the cycle the provider is, when the cycle steps
	// through something other than the options. AtLabel is what the
	// terminal shows by the message box there.
	At      string `json:"at,omitempty"`
	AtLabel string `json:"atLabel,omitempty"`
	// Flag is what the session was started with that makes the provider ask
	// for nothing whatever its mode, in the provider's own words.
	Flag string `json:"flag,omitempty"`
	// Title heads the list where the terminal gives it one.
	Title string `json:"title,omitempty"`
}

// Mode is one of a provider's modes.
type Mode struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Description is what the provider's terminal says the mode does.
	Description string `json:"description,omitempty"`
	// Hint is the line the terminal shows by the message box in this mode.
	Hint string `json:"hint,omitempty"`
	// Open means the provider asks for nothing in this mode. Only the
	// person's own pick puts a session in one.
	Open bool `json:"open,omitempty"`
	// Confirm is what the terminal asks before it enters the mode.
	Confirm *Confirm `json:"confirm,omitempty"`
}

// Confirm is a provider's own question before a mode is entered.
type Confirm struct {
	Title  string `json:"title"`
	Body   string `json:"body"`
	Accept string `json:"accept"`
	Cancel string `json:"cancel"`
}

// Around is what the provider's terminal shows around its message box, in
// the terminal's own words.
type Around struct {
	// Agents are the provider subagents offered for explicit mentions.
	Agents []string `json:"agents,omitempty"`
	// Placeholder is the dim text of an empty box.
	Placeholder string `json:"placeholder,omitempty"`
	// Items are the parts of the status line, such as the model and its
	// thinking level, in the terminal's order.
	Items []string `json:"items,omitempty"`
	// Meter is how much of the context is left or used, as the terminal words it.
	Meter string `json:"meter,omitempty"`
	// Context is what fills the context window, once the provider has told.
	Context *Context `json:"context,omitempty"`
	// Empty is the hint under an empty box, Drafting the hint beside a draft
	// while a turn runs, and Working the hint beside the working mark.
	Empty    string `json:"empty,omitempty"`
	Drafting string `json:"drafting,omitempty"`
	Working  string `json:"working,omitempty"`
	// Queue are the messages the person sent that wait for the turn to end,
	// in the order they will go, under the heading the terminal gives them.
	Queue      []Queued `json:"queue,omitempty"`
	QueueTitle string   `json:"queueTitle,omitempty"`
	// Suggestion is the prompt the provider suggests the person send next,
	// shown dimmed in the empty box until they type.
	Suggestion string `json:"suggestion,omitempty"`
	// Rewind are the ways the provider can go back to an earlier message
	// of the person's, in the order its terminal offers them: both, the
	// conversation alone, or the files alone. Empty means it cannot.
	Rewind []string `json:"rewind,omitempty"`
	// Goal is the active session goal shown around the box, when one is set.
	Goal string `json:"goal,omitempty"`
	// Title is a provider-configured title line shown for the session.
	Title string `json:"title,omitempty"`
	// Tasks are the live background tasks or shells running in the session.
	Tasks []BackgroundTask `json:"tasks,omitempty"`
}

// Context is how full a session's context window is and what fills it, in
// tokens and as the provider itself counts them.
type Context struct {
	// Left is the share that is left, in percent, as the provider's own meter
	// counts it. Size is the whole window, and zero when it is not known.
	Left int64 `json:"left"`
	Used int64 `json:"used"`
	Size int64 `json:"size,omitempty"`
	// Parts are what the used tokens are. They are empty when the provider
	// told only how many there are.
	Parts []ContextPart `json:"parts,omitempty"`
	// Held is what the provider keeps free to compact in.
	Held int64 `json:"held,omitempty"`
	// Note is what a person has to know to read the numbers.
	Note string `json:"note,omitempty"`
}

// ContextPart is one part of the tokens in use.
type ContextPart struct {
	Name   string `json:"name"`
	Tokens int64  `json:"tokens"`
}

// Request is the context as the provider's last request to the model filled
// it: what was read from a cache, what was new, and what the model wrote.
// A provider counts the parts apart from the whole, and after a compaction
// tells the whole alone. Parts that do not add up to used are left out.
func Request(used, cached, fresh, thinking, reply int64) []ContextPart {
	if cached < 0 || fresh < 0 || thinking < 0 || reply < 0 || cached+fresh+thinking+reply != used {
		return nil
	}
	var parts []ContextPart
	for _, part := range []ContextPart{{"Reused from cache", cached}, {"New in last request", fresh}, {"Thinking", thinking}, {"Reply", reply}} {
		if part.Tokens > 0 {
			parts = append(parts, part)
		}
	}
	return parts
}

// BackgroundTask is one running background shell, terminal or subagent shown
// in the composer footer with explicit open/stop actions.
type BackgroundTask struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Kind        string `json:"kind,omitempty"`
	Status      string `json:"status,omitempty"`
	ViewCommand string `json:"viewCommand,omitempty"`
	ViewArgs    string `json:"viewArgs,omitempty"`
	StopCommand string `json:"stopCommand,omitempty"`
	StopArgs    string `json:"stopArgs,omitempty"`
}

// The ways a provider can go back to an earlier message.
const (
	RewindBoth          = "both"
	RewindConversation  = "conversation"
	RewindCode          = "code"
	RewindSummarizeFrom = "summarize_from"
	RewindSummarizeUpTo = "summarize_up_to"
)

// Cut takes a message of the person's and everything after it out of the
// conversation, once the provider has gone back to before it. A sink that
// only records has nothing to take out.
func Cut(to Sink, id string) {
	if holder, ok := to.(interface{ Cut(string) }); ok {
		holder.Cut(id)
	}
}

// Queued is a message the person sent that waits for the provider's turn to end.
type Queued struct {
	ID string `json:"id"`
	// Text is the message cut to one line. The whole of it comes back when
	// it is taken out of the queue.
	Text string `json:"text"`
}

// PublishAround tells the window what to show around the message box. A
// sink that only records the conversation has no need for it.
func PublishAround(to Sink, around Around) {
	if listener, ok := to.(interface{ Around(Around) }); ok {
		listener.Around(around)
	}
}

// PublishModes tells the window the provider's mode and the modes on offer.
// A sink that only records the conversation has no need for them.
func PublishModes(to Sink, modes Modes) {
	if listener, ok := to.(interface{ Modes(Modes) }); ok {
		listener.Modes(modes)
	}
}

// Settings are what a session is started with again to go on as it is: its
// mode, model and thinking level, in the words its provider's launch takes.
// Each is what the provider confirmed, or what the session was started with.
type Settings struct{ Mode, Model, Effort string }

// PublishSettings passes on what the session is to be started with again.
func PublishSettings(to Sink, settings Settings) {
	if listener, ok := to.(interface{ Settings(Settings) }); ok {
		listener.Settings(settings)
	}
}

// Update is one change to a conversation, as a Host tells it. Exactly one
// field is set.
type Update struct {
	Commands []SlashCommand `json:"commands,omitempty"`
	Modes    *Modes         `json:"modes,omitempty"`
	Around   *Around        `json:"around,omitempty"`
	// Snapshot is the whole conversation. It is the first thing a listener
	// is told, and it is told again in place of changes the listener was too
	// slow to take.
	Snapshot *Snapshot `json:"snapshot,omitempty"`
	// Item is a new item, or an item's new form.
	Item *Item `json:"item,omitempty"`
	// Append adds to an item that is still being written.
	Append *Append `json:"append,omitempty"`
	State  *State  `json:"state,omitempty"`
	// Panel is the command screen that is open now.
	Panel *Panel `json:"panel,omitempty"`
}

// Snapshot is a whole conversation.
type Snapshot struct {
	Commands []SlashCommand `json:"commands,omitempty"`
	Modes    *Modes         `json:"modes,omitempty"`
	Around   *Around        `json:"around,omitempty"`
	Panel    *Panel         `json:"panel,omitempty"`
	Items    []Item         `json:"items"`
	State    State          `json:"state"`
}

// Append adds text to an item's Text, or to its tool's Output.
type Append struct {
	ID     string `json:"id"`
	Text   string `json:"text,omitempty"`
	Output string `json:"output,omitempty"`
}

// Operations a listener may ask for.
const (
	OpSend        = "send"
	OpDraft       = "draft"
	OpSlash       = "slash"
	OpMode        = "mode"
	OpShell       = "shell"
	OpUnqueue     = "unqueue"
	OpSteerQueued = "steer_queued"
	OpRewind      = "rewind"
	OpAnswer      = "answer"
	OpInterrupt   = "interrupt"
	OpWarm        = "warm"
	OpPress       = "press"
)

// Command is what the person does in the window. Relay passes it on as it
// is: it never makes one up.
type Command struct {
	Goal    *events.GoalChange `json:"goal,omitempty"`
	Op      string             `json:"op"`
	Draft   *Draft             `json:"draft,omitempty"`
	Request string             `json:"request,omitempty"`
	// Name is the provider command, the mode to change to, or the queued
	// message to take back. Text holds a
	// command's arguments.
	Name string `json:"name,omitempty"`
	// Text is the message to send, what the person wrote as an answer, or
	// the shell command they typed after "!".
	Text string `json:"text,omitempty"`
	// Ask is the item being answered, or the message to go back to, and
	// Option the answer chosen, or what to take back with the message.
	Ask    string `json:"ask,omitempty"`
	Option string `json:"option,omitempty"`
	// Answers are the options picked for each question, by question ID.
	Answers map[string][]string `json:"answers,omitempty"`
	// Press is what the person clicked in a command screen.
	Press *Press `json:"press,omitempty"`
}

// Driver runs one provider without its screen.
type Driver interface {
	// Run starts the provider and returns when it has gone. Everything it
	// says goes to the sink.
	Run(ctx context.Context, to Sink) error
	// Send gives the provider a message from the person.
	Send(text string) error
	// Answer gives the provider the person's answer to an ask.
	Answer(c Command) error
	// Interrupt stops the turn the provider is in. The provider stays.
	Interrupt() error
}

// Sink is where a Driver says what happens.
type Sink interface {
	// Put adds an item, or replaces the one with the same ID.
	Put(Item)
	// Append adds text to an item, and Output to its tool's output.
	Append(id, text string)
	Output(id, text string)
	// Finish marks an item as complete.
	Finish(id string)
	State(State)
	// Report tells Relay's own record of the session what the provider did.
	Report(events.Event)
	// Usage tells of the subscription limits the provider reported.
	Usage([]usage.Reading)
	// Models tells of the models the provider's tool said it offers.
	Models(models.List)
}

// Socket is where a session's host listens, in the folder Relay keeps for them.
func Socket(dir, session string) string {
	return filepath.Join(dir, session+".sock")
}

// outputLimit is the most of a tool's output that is kept. A build log can
// run to megabytes, and the window shows the end of it.
const outputLimit = 64 << 10

// Clip cuts a tool's output to what is kept, keeping the end.
func Clip(output string) string {
	if len(output) <= outputLimit {
		return output
	}
	cut := len(output) - outputLimit
	// Not in the middle of a character.
	for cut < len(output) && output[cut]&0xC0 == 0x80 {
		cut++
	}
	return "…" + output[cut:]
}
