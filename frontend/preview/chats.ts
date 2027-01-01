// The demo sessions' conversations, and a stand-in for the Chats service that
// plays them: text arrives a few characters at a time, a command prints as it
// runs, and an answer clicked in the window moves the conversation on.
import { Events } from "./runtime";
import { RelayChatEnded, RelayChatUpdated } from "./events";
import { running } from "./modes";
import type { Modes } from "./modes";
import { screens } from "./panels";
import type { Panel, Press } from "./panels";

type Option = { id: string; label: string; hint?: string; style?: string; default?: boolean };
type Question = { id: string; header: string; text: string; options: Option[]; many: boolean };
type Tool = { verb: string; title: string; output: string; diff: string; added: number; removed: number; status: string; agentType?: string; progress?: string; tokens?: number; toolsUsed?: number; images?: string[] };
type Ask = { kind: string; title: string; detail: string; heading?: string; note?: string; prompt?: string; reason?: string; diff?: string; options: Option[]; questions: Question[]; answer: string };
type CardAction = { label: string; command: string; args?: string; warn?: boolean };
type Item = { id: string; kind: string; text: string; done: boolean; warn?: boolean; parent?: string; tool?: Tool; ask?: Ask; tasks?: { text: string; state: string }[]; card?: { title: string; lead?: string; body?: string; actions?: CardAction[]; sections: { title?: string; rows: { label: string; value?: string; note?: string; warn?: boolean; taskId?: string; taskOutput?: boolean; actions?: CardAction[] }[] }[] }; atMs: number; tookMs?: number };
type Doing = { status: string; kind: string; message: string; sinceMs: number };
type SlashCommand = { name: string; description: string; argument: string; current?: string; choices?: { id: string; label: string }[] };
type Update = { modes?: Modes; snapshot?: { commands?: SlashCommand[]; modes?: Modes; items: Item[]; state: Doing }; item?: Item; append?: { id: string; text?: string; output?: string }; state?: Doing; panel?: Panel };

// What each provider offers in a session, as its host tells the window: its own commands and
// skills, and pickers for what can be changed while it runs.
const pick = (...ids: string[]) => ids.map((id) => ({ id, label: id }));
const offered: Record<string, SlashCommand[]> = {
  claude: [
    { name: "fast", description: "Set Fast mode for this session", argument: "", current: "off", choices: pick("on", "off") },
    { name: "thinking", description: "Set extended thinking", argument: "", current: "on", choices: pick("on", "off") },
    { name: "tasks", description: "List background tasks", argument: "" },
    { name: "mcp", description: "Manage MCP servers", argument: "" },
    { name: "plugin", description: "Manage Claude Code plugins", argument: "" },
    { name: "sandbox", description: "Toggle sandbox for this session", argument: "", current: "off", choices: pick("on", "off") },
    { name: "model", description: "Switch the model", argument: "", current: "opus", choices: [{ id: "fable", label: "Fable" }, { id: "opus", label: "Opus" }, { id: "haiku", label: "Haiku" }] },
    { name: "effort", description: "Set thinking effort", argument: "", current: "high", choices: pick("low", "medium", "high", "xhigh", "max") },
    { name: "goal", description: "Keep working until a goal is met", argument: "[goal or clear]" },
    { name: "compact", description: "Summarise the conversation to free context", argument: "[instructions]" },
    { name: "review", description: "Review the changes on this branch", argument: "[instructions]" },
    { name: "release-notes", description: "Draft release notes from the commits since the last tag", argument: "[version]" },
    { name: "test-plan", description: "Write a test plan for the change in hand", argument: "[scope]" },
  ],
  codex: [
    { name: "model", description: "Switch the model for this thread", argument: "model", current: "gpt-6.2-sol", choices: [{ id: "gpt-6.3-astra", label: "Astra" }, { id: "gpt-6.2-sol", label: "Sol" }, { id: "gpt-6-luna", label: "Luna" }] },
    { name: "effort", description: "Set reasoning effort", argument: "", current: "medium", choices: pick("low", "medium", "high", "xhigh") },
    { name: "plan", description: "Switch to plan mode", argument: "[task]" },
    { name: "status", description: "Show the thread's model, effort and sandbox", argument: "" },
    { name: "persistent", description: "enable persistent mode", argument: "" },
    { name: "permissions", description: "choose what Codex is allowed to do", argument: "" },
    { name: "config", description: "configure Codex preferences", argument: "" },
    { name: "theme", description: "choose a syntax highlighting theme", argument: "" },
    { name: "hooks", description: "view and manage lifecycle hooks", argument: "" },
    { name: "goal", description: "Show or update the task goal", argument: "[objective, edit, pause, resume or clear]" },
    { name: "review", description: "Review uncommitted changes or give instructions", argument: "[instructions]" },
    { name: "test-plan", description: "Write a test plan for the change in hand", argument: "[task]" },
  ],
  antigravity: [
    { name: "model", description: "Switch the model for this session", argument: "", current: "gemini-4-neon", choices: [{ id: "gemini-4-neon", label: "Gemini 4 Neon" }, { id: "gemini-4-hydrogen", label: "Gemini 4 Hydrogen" }] },
    { name: "effort", description: "Change the thinking level", argument: "", current: "high", choices: pick("low", "medium", "high", "xhigh") },
    { name: "status", description: "Show the model, thinking level and mode", argument: "" },
    { name: "rename", description: "Rename this conversation", argument: "" },
    { name: "goal", description: "Run until the specified goal is completely finished.", argument: "goal" },
    { name: "compact", description: "Compact the conversation now", argument: "" },
  ],
};

// What a conversation needs from the rest of the demo: whether a session runs, and a way to change its state.
type Host = {
  live: (session: string) => boolean;
  provider: (session: string) => string;
  mode: (session: string) => string;
  state: (session: string, status: string, kind?: string, asks?: string) => void;
  // goal is told when a goal is set that another model is to check.
  goal: (session: string, goal: string) => void;
};

const minute = 60_000;
const now = Date.now();
let made = 0;
const fresh = (kind: string) => kind + ":" + ++made;

const doing = (status: string, kind = "", sinceMs = 0): Doing => ({ status, kind, message: "", sinceMs });
const said = (text: string, ago = 0): Item => ({ id: fresh("user"), kind: "user", text, done: true, atMs: now - ago * minute });
const reply = (text: string, more: Partial<Item> = {}): Item => ({ id: fresh("text"), kind: "text", text, done: true, atMs: now, ...more });
const thought = (text: string, tookMs: number, more: Partial<Item> = {}): Item => ({ id: fresh("thinking"), kind: "thinking", text, done: true, atMs: now, tookMs, ...more });
const note = (text: string): Item => ({ id: fresh("notice"), kind: "notice", text, warn: !text.startsWith("Stopped"), done: true, atMs: now });
const step = (verb: string, title: string, tool: Partial<Tool> = {}, more: Partial<Item> = {}): Item => {
  const diff = tool.diff ?? "";
  const lines = diff ? diff.split("\n") : [];
  return {
    id: fresh("tool"), kind: "tool", text: "", done: true, atMs: now,
    tool: { verb, title, output: "", diff, added: lines.filter((l) => l.startsWith("+")).length, removed: lines.filter((l) => l.startsWith("-")).length, status: "ok", ...tool },
    ...more,
  };
};
// Claude Code's own answers to a command, as its terminal words them.
const allow: Option[] = [
  { id: "allow", label: "Yes", style: "allow", default: true },
  { id: "always:0", label: "Yes, and don't ask again for: `git stash drop`", hint: "Saved for this project in .claude/settings.local.json", style: "always" },
  { id: "deny", label: "No", style: "deny" },
];
const permission = (title: string, detail: string, options = allow): Item => ({
  id: fresh("ask"), kind: "ask", text: "", done: false, atMs: now,
  ask: { kind: "permission", title, detail, heading: "Bash command", note: "Drop the stash of the earlier attempt", prompt: "Do you want to proceed?", reason: "Tell Claude Code what to do differently", options, questions: [], answer: "" },
});
const question = (questions: Question[]): Item => ({
  id: fresh("ask"), kind: "ask", text: "", done: false, atMs: now,
  ask: { kind: "question", title: "Has a question", detail: questions.map((q) => q.text).join("\n"), options: [], questions, answer: "" },
});

const attachDiff = [
  " func (s *Session) Attach() error {",
  "-\treturn s.subscribe()",
  "+\ts.mu.Lock()",
  "+\tdefer s.mu.Unlock()",
  "+\tif s.attached {",
  "+\t\treturn nil",
  "+\t}",
  "+\ts.attached = true",
  "+\treturn s.subscribe()",
  " }",
  " ⋯",
  " func (s *Session) Detach() {",
  " \ts.mu.Lock()",
  " \tdefer s.mu.Unlock()",
  "+\t// The next window to open the session subscribes again.",
  "+\ts.attached = false",
  " \ts.unsubscribe()",
  " }",
].join("\n");

const weeklyDiff = [
  " func (r *Reader) Read(ctx context.Context) ([]usage.Reading, error) {",
  " \tquota, err := r.quota(ctx)",
  " \tif err != nil {",
  " \t\treturn nil, err",
  " \t}",
  "-\treturn []usage.Reading{window(quota.FiveHour)}, nil",
  "+\treadings := []usage.Reading{window(quota.FiveHour)}",
  "+\tif quota.Weekly != nil {",
  "+\t\treadings = append(readings, week(*quota.Weekly))",
  "+\t}",
  "+\treturn readings, nil",
  " }",
  " ⋯",
  "+// week turns the weekly quota into a reading. Its reset is a date, not a duration.",
  "+func week(q quota) usage.Reading {",
  "+\treturn usage.Reading{Key: \"week\", Left: q.Remaining, ResetsAt: q.ResetsAt}",
  "+}",
].join("\n");

const testDiff = [
  "+func TestAttachTwice(t *testing.T) {",
  "+\ts := newSession(t)",
  "+\tvar wg sync.WaitGroup",
  "+\tfor range 2 {",
  "+\t\twg.Add(1)",
  "+\t\tgo func() {",
  "+\t\t\tdefer wg.Done()",
  "+\t\t\tif err := s.Attach(); err != nil {",
  "+\t\t\t\tt.Error(err)",
  "+\t\t\t}",
  "+\t\t}()",
  "+\t}",
  "+\twg.Wait()",
  "+\tif got := s.subscriptions(); got != 1 {",
  "+\t\tt.Fatalf(\"subscriptions = %d, want 1\", got)",
  "+\t}",
  "+}",
].join("\n");

const pipeline = `## Import pipeline

The importer runs as four stages. Each one can fail on its own and report the rows it refused.

| Stage | Reads | Writes | Fails when |
| --- | --- | --- | --- |
| Decode | the uploaded file | rows as text | the file is not UTF-8 or UTF-16 |
| Map | rows as text | typed records | a required column is missing |
| Check | typed records | accepted and refused rows | never: a bad row is refused, not fatal |
| Store | accepted rows | \`imports\` and \`import_rows\` | the batch cannot be committed |

### What to build first

1. **Decode and Map**, behind one function, so the column mapping can be tested with small files
2. **Check**, with one rule for each column
3. **Store**, last: it is the only stage that touches the database

The mapping is data, not code:

\`\`\`go
var columns = map[string]Field{
	"customer_id": {Name: "CustomerID", Required: true},
	"signup_date": {Name: "SignedUp", Parse: date("2006-01-02")},
	"plan":        {Name: "Plan", OneOf: []string{"free", "team", "business"}},
}
\`\`\`

Dates follow [RFC 3339](https://www.rfc-editor.org/rfc/rfc3339) wherever the export allows it. *Three* of the sample exports use day-first dates, so \`Parse\` stays configurable for each column.`;

type Talk = { items: Item[]; state: Doing };

// The conversations the demo opens with, by session.
function opening(): Record<string, Talk> {
  const survey = step("Delegated", "Survey the CSV exports", { agentType: "Explore", progress: "Compared 3 CSV schemas", toolsUsed: 2, tokens: 4200 });
  const stash = permission("Asks before running", "git stash drop");
  const findings = "relay task findings '\n1. internal/providers/codex/chat.go:1490 counts helper threads only, so a command that outlives the turn still shows as Complete. Track terminal starts and exits before the completion alert.\n2. internal/usage/limits.go:134 reads the weekly limit twice when both windows reset at once.'";
  const report = permission("Asks before running", findings, [
    { id: "allow", label: "Yes, proceed", style: "allow", default: true, key: "y" },
    { id: "always", label: "Yes, and don't ask again for commands that start with `" + findings + "`", style: "always", key: "p" },
    { id: "cancel", label: "No, and tell Codex what to do differently", style: "deny", key: "n" },
  ]);
  report.ask = { ...report.ask!, heading: "", note: "Reason: May I send the review findings to the session that asked?", prompt: "Would you like to run the following command?", reason: "Tell Codex what to do differently" };
  return {
    e0a1b2c3d4e5f601: { state: doing("blocked", "permission"), items: [report] },
    a1b2c3d4e5f60001: {
      state: doing("blocked", "permission"),
      items: [
        said("Make reattach safe when two windows open the same session.", 4),
        thought("Two windows can call `Attach` at once and both pass the nil check. The session mutex already guards `Detach`, so taking it in `Attach` closes the gap without a new lock.", 6200),
        reply("I'll guard `Attach` with the session mutex, then cover it with a test.\n\n- Take `s.mu` at the top of `Attach`, as `Detach` already does\n- Return early when the session is **already attached**, so a second window subscribes once"),
        step("Edited", "internal/session/session.go", { diff: attachDiff }),
        step("Ran", "go test -race ./internal/session/", { output: "ok  \trelay/internal/session\t1.284s" }),
        reply("The race detector is quiet with two windows attaching at once. The plan is on [one page](/tmp/reattach-plan.html), with two choices for you. One thing left: I stashed an earlier attempt before starting, and it is no longer needed."),
        stash,
      ],
    },
    a1b2c3d4e5f60002: {
      state: doing("blocked", "question"),
      items: [
        said("Show when each limit resets on the usage page.", 6),
        step("Read", "internal/usage/reading.go"),
        step("Searched", "ResetsAt", { output: "internal/usage/reading.go:18\ninternal/usage/codex.go:71\ninternal/usage/antigravity.go:64\ninternal/desktop/usage.go:112" }),
        reply("Every reader already returns its reset as a UTC time, so the page only has to format it. Two choices are yours before I write that."),
        question([
          { id: "0", header: "Time zone", text: "Which time zone should reset times be shown in?", many: false, options: [
            { id: "Local time", label: "Local time", hint: "Follows this Mac's clock, as the menu bar does" },
            { id: "UTC", label: "UTC", hint: "Matches what the providers report" },
          ] },
          { id: "1", header: "Format", text: "What should a reset time show?", many: true, options: [
            { id: "Time left", label: "Time left", hint: "in 2h 45m" },
            { id: "Clock time", label: "Clock time", hint: "at 16:30" },
            { id: "The day", label: "The day", hint: "for limits that reset more than a day away" },
          ] },
        ]),
      ],
    },
    a1b2c3d4e5f60003: {
      state: doing("done"),
      items: [
        said("Add a reader for the weekly limit.", 31),
        thought("The quota call already returns a weekly block that the reader drops. Reading it is a small change, and the reset needs its own type because it is a date.", 3100),
        step("Read", "internal/usage/antigravity.go"),
        step("Edited", "internal/usage/antigravity.go", { diff: weeklyDiff }),
        step("Updated Plan", "", { output: "The readers are done, so the page is next." }, { tasks: [{ text: "Read each provider's reset time", state: "done" }, { text: "Format it on the Usage page", state: "active" }, { text: "Cover both in a test", state: "pending" }] }),
        step("Ran", "go test ./internal/usage/", { output: "ok  \trelay/internal/usage\t0.412s" }),
        reply("The weekly limit is read and stored beside the 5-hour window. All tests pass.\n\nThe usage page picks it up with no change: it draws every reading a provider returns."),
      ],
    },
    a1b2c3d4e5f60004: {
      state: doing("idle"),
      items: [
        said("Outline the import pipeline before we build it. Look at the sample exports first.", 58),
        thought("The exports decide the stages, so they are read before anything is proposed. A helper can survey them while the outline waits.", 4400),
        survey,
        step("Read", "testdata/export-2026-11.csv", {}, { parent: survey.id }),
        step("Searched", "customer_id", { output: "testdata/export-2026-09.csv:1\ntestdata/export-2026-10.csv:1\ntestdata/export-2026-11.csv:1" }, { parent: survey.id }),
        reply("The three exports share 11 of their 14 columns. `customer_id` is in all of them, and 14 rows of the newest file leave it empty.", { parent: survey.id }),
        reply(pipeline),
      ],
    },
    a1b2c3d4e5f60006: {
      state: doing("done"),
      items: [
        said("Check whether the reconnect test covers simultaneous connections. Report any missing case.", 48),
        step("Read", "internal/session/reconnect_test.go"),
        step("Searched", "t.Parallel", { output: "internal/session/session_test.go:44\ninternal/session/launcher_test.go:23" }),
        step("Ran", "go test -race -run Reconnect ./internal/session/", { status: "denied" }),
        reply("The current test covers sequential reconnects only: `TestReconnect` opens one window, closes it and opens the next.\n\nNothing attaches from two goroutines at once. Add a parallel attach test and run it with the Go race detector. I could not run the tests myself: this session is read-only."),
      ],
    },
    a1b2c3d4e5f60008: {
      state: doing("idle"),
      items: [
        said("Map the CSV columns of the sample export to the import schema. List every column that has no match.", 19),
        step("Ran", "head -1 testdata/export.csv", { status: "failed", output: "head: testdata/export.csv: No such file or directory" }),
        step("Searched", "testdata/export-*.csv", { output: "testdata/export-2026-09.csv\ntestdata/export-2026-10.csv\ntestdata/export-2026-11.csv" }),
        step("Read", "testdata/export-2026-11.csv"),
        reply("Eleven columns map directly. Three have no match in the schema:\n\n- `region_code`\n- `legacy_tier`\n- `notes`\n\nShould rows with an empty customer ID be skipped or reported? The sample file has 14 of them."),
      ],
    },
  };
}

// What the working demo session does while it is watched: it writes a test, runs it and says what it found.
const racing = [
  "=== RUN   TestAttachTwice",
  "--- PASS: TestAttachTwice (0.02s)",
  "=== RUN   TestAttachAfterDetach",
  "--- PASS: TestAttachAfterDetach (0.01s)",
  "=== RUN   TestReconnect",
  "--- PASS: TestReconnect (0.31s)",
  "=== RUN   TestReconnectKeepsScrollback",
  "--- PASS: TestReconnectKeepsScrollback (0.28s)",
  "=== RUN   TestDetachTwice",
  "--- PASS: TestDetachTwice (0.00s)",
  "PASS",
  "ok  \trelay/internal/session\t2.117s",
];
const verdict = `The regression test is in and green under the race detector, 20 runs in a row.

### What it covers

- Two goroutines call \`Attach\` on the same session at the same moment
- Exactly **one** subscription exists afterwards
- A \`Detach\` followed by an \`Attach\` subscribes again

It fails on the commit before the fix, with the detector pointing at \`session.go:42\`, which is the read the mutex now guards.`;

// long makes a conversation of many items, for looking at how a long session scrolls.
function long(count: number): Item[] {
  const words = "the session mutex guards attach and detach so a second window subscribes once and the reader returns every limit it finds with its reset time".split(" ");
  let seed = 7;
  const next = (below: number) => (seed = (seed * 1103515245 + 12345) & 0x7fffffff) % below;
  const sentence = (length: number) => Array.from({ length }, () => words[next(words.length)]).join(" ");
  const items: Item[] = [];
  for (let i = 0; items.length < count; i++) {
    const turn = i + 1;
    items.push(said(`Turn ${turn}: ${sentence(8 + next(14))}.`));
    if (next(3) === 0) items.push(thought(sentence(30), 2000 + next(9000)));
    items.push(reply(`Looking at turn ${turn}. ${sentence(20 + next(30))}.\n\n- \`${words[next(words.length)]}\` ${sentence(6)}\n- **${words[next(words.length)]}** ${sentence(9)}`));
    for (let s = 0, steps = 2 + next(5); s < steps; s++) {
      const kind = next(4);
      if (kind === 0) items.push(step("Read", `internal/${words[next(words.length)]}/${words[next(words.length)]}.go`));
      else if (kind === 1) items.push(step("Edited", `internal/session/${words[next(words.length)]}.go`, { diff: next(2) ? attachDiff : testDiff }));
      else items.push(step("Ran", `go test -race -run ${words[next(words.length)]} ./internal/...`, { output: Array.from({ length: 1 + next(40) }, (_, n) => `ok  \trelay/internal/${words[(n + turn) % words.length]}\t0.${100 + next(900)}s`).join("\n") }));
    }
    items.push(reply(next(4) === 0 ? pipeline : `${sentence(25 + next(40))}.\n\n${sentence(18)}.`));
  }
  return items.slice(0, count);
}

// attached is a file as Relay hands it to the message box: pictures with what
// is in them, text as text, and a copy of any other.
const pictures: Record<string, string> = { png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", gif: "image/gif", webp: "image/webp" };
function attached(name: string, data: string) {
  const ext = name.split(".").pop()!.toLowerCase();
  if (pictures[ext]) return { kind: "image", name, mediaType: pictures[ext], data };
  if (/^(docx|xlsx|pptx)$/.test(ext)) return { kind: "file", name: name.slice(0, -ext.length) + "md", mediaType: "text/plain", data };
  if (/^(zip|mov|mp4|heic)$/.test(ext)) return { kind: "copy", name, path: "/Users/sam/Library/Application Support/Relay/attachments/drafts/a/" + name };
  return { kind: "file", name, mediaType: ext === "pdf" ? "application/pdf" : "text/plain", data };
}

export function conversations(host: Host) {
  const talks = opening();
  const views = new Map<string, string>();
  // Timers of the turn a session is in, so Stop can end it.
  const turns = new Map<string, number[]>();
  const started = new Set<string>();
  let opened = 0;

  // The address can ask for a long conversation in "Import pipeline": add ?long=3000.
  // With &writing it keeps a reply arriving at its end.
  const params = new URLSearchParams(location.search);
  const many = Number(params.get("long"));
  if (many > 0) talks.a1b2c3d4e5f60004 = { state: doing("idle"), items: long(many) };

  const talk = (session: string) => (talks[session] ??= { state: doing("idle"), items: [] });
  const tell = (session: string, updates: Update[]) => {
    for (const [view, of] of views) if (of === session) void Events.Emit(RelayChatUpdated, { view, updates: structuredClone(updates), problem: "" });
  };
  const put = (session: string, item: Item) => {
    const items = talk(session).items;
    const at = items.findIndex((one) => one.id === item.id);
    if (at < 0) items.push(item);
    else items[at] = item;
    tell(session, [{ item }]);
  };
  const state = (session: string, next: Doing, asks = "") => {
    talk(session).state = next;
    tell(session, [{ state: next }]);
    host.state(session, next.status, next.kind, asks);
  };
  const after = (session: string, ms: number, work: () => void) => {
    const timers = turns.get(session) ?? [];
    turns.set(session, timers);
    timers.push(window.setTimeout(work, ms));
  };

  // write adds a reply a few characters at a time, as a provider streams it, then calls then.
  function write(session: string, kind: "text" | "thinking", text: string, then: () => void) {
    const item: Item = { id: fresh(kind), kind, text: "", done: false, atMs: Date.now() };
    put(session, item);
    let at = 0;
    const more = () => {
      const size = 3 + ((at * 7) % 9);
      const piece = text.slice(at, at + size);
      at += size;
      item.text += piece;
      tell(session, [{ append: { id: item.id, text: piece } }]);
      if (at < text.length) return after(session, 28, more);
      item.done = true;
      if (kind === "thinking") item.tookMs = Date.now() - item.atMs;
      put(session, item);
      then();
    };
    after(session, 120, more);
  }

  // run shows a command printing its lines one by one, then calls then.
  function run(session: string, title: string, lines: string[], every: number, then: () => void) {
    const item = step("Ran", title, { status: "running" }, { done: false, atMs: Date.now() });
    put(session, item);
    let at = 0;
    const more = () => {
      const piece = (at ? "\n" : "") + lines[at++];
      item.tool!.output += piece;
      tell(session, [{ append: { id: item.id, output: piece } }]);
      if (at < lines.length) return after(session, every, more);
      item.tool = { ...item.tool!, status: "ok" };
      item.done = true;
      put(session, item);
      then();
    };
    after(session, every, more);
  }

  const finish = (session: string) => state(session, doing("done"));
  const work = (session: string) => state(session, doing("working", "", Date.now()));

  // The delegation that is working when the demo opens carries on once it is looked at.
  function regression(session: string) {
    talks[session] = {
      state: doing("working", "", Date.now() - 42_000),
      items: [
        said("Add a regression test for attaching twice. It passes when go test -race ./internal/session/ is green.", 3),
        thought("The fix is the mutex in `Attach`. A test that attaches from two goroutines fails without it, as long as the race detector is on.", 5200),
        step("Read", "internal/session/session.go"),
        step("Edited", "internal/session/session_test.go", { diff: testDiff }),
      ],
    };
    run(session, "go test -race -count=20 -v ./internal/session/", racing, 650, () => write(session, "text", verdict, () => finish(session)));
  }
  if (params.has("writing") && many > 0) {
    const endless = () => write("a1b2c3d4e5f60004", "text", verdict, endless);
    talks.a1b2c3d4e5f60004.state = doing("working", "", Date.now());
    host.state("a1b2c3d4e5f60004", "working");
    endless();
  }

  // answered says how an ask reads once the person has dealt with it.
  function answered(ask: Ask, option: string, answers: Record<string, string[]>, text: string): string {
    if (ask.kind === "question") return option === "deny" ? "Skipped" : [...Object.values(answers).flat(), text].filter(Boolean).join(", ");
    return option === "deny" ? (text ? "No: " + text : "No") : ask.options.find((one) => one.id === option)?.label ?? "Yes";
  }

  // What each provider's terminal shows around its box.
  const around = (provider: string, hint = "") => provider === "codex"
    ? { placeholder: "Ask Codex to do anything", items: ["gpt-6.2-sol high", "~/Developer/relay"], meter: "72% context left", context: { left: 72, used: 84800, size: 272000, note: "Codex leaves its first 12K out of the percentage.", parts: [{ name: "Reused from cache", tokens: 75400 }, { name: "New in last request", tokens: 7300 }, { name: "Thinking", tokens: 1300 }, { name: "Reply", tokens: 800 }] }, empty: "? for shortcuts", drafting: "tab to queue message", working: "esc to interrupt" }
    : provider === "antigravity"
      ? { placeholder: hint, items: ["Gemini 4 Neon (high)"], meter: "ctx 42%", context: { left: 58, used: 440400, size: 1048576, parts: [{ name: "Reused from cache", tokens: 421900 }, { name: "New in last request", tokens: 16800 }, { name: "Thinking", tokens: 900 }, { name: "Reply", tokens: 800 }] }, working: "esc to interrupt" }
      : {
        agents: ["Explore", "Plan", "reviewer"],
        items: ["claude-opus-5-5 high"],
        meter: "64% context left",
        context: { left: 64, used: 360000, size: 1000000, held: 33000, parts: [{ name: "System prompt", tokens: 3100 }, { name: "System tools", tokens: 11300 }, { name: "Memory files", tokens: 2600 }, { name: "Skills", tokens: 13200 }, { name: "Messages", tokens: 329800 }] },
        empty: "? for shortcuts",
        working: "esc to interrupt",
        goal: "Ship harness parity",
        tasks: [{ id: "preview", label: "Run the frontend preview", kind: "local_bash", viewCommand: "tasks", viewArgs: "output preview", stopCommand: "tasks", stopArgs: "stop preview" }],
        rewind: ["both", "conversation", "code", "summarize_from", "summarize_up_to"],
      };

  // Each session's mode, as its stand-in provider would report it.
  const moded = new Map<string, Modes>();
  const modes = (session: string) => {
    if (!moded.has(session)) moded.set(session, running(host.provider(session), host.mode(session)));
    return moded.get(session)!;
  };

  // The command screen each view has open.
  const panels = new Map<string, Panel>();
  const panel = (view: string, next: Panel) => {
    if (next.command) panels.set(view, next);
    else panels.delete(view);
    void Events.Emit(RelayChatUpdated, { view, updates: [{ panel: structuredClone(next) }], problem: "" });
  };

  const service = {
    Warm: async (_view: string) => {},
    Press: async (view: string, press: Press) => {
      const open = panels.get(view);
      if (!open) throw new Error("that screen has changed: look at it again");
      if (press.kind === "close" || !open.page) return panel(view, { command: "" });
      const next = screens[open.command.slice(1)].press(open.page, press);
      if (next.page) return panel(view, { command: open.command, page: next.page });
      panel(view, { command: "" });
      if (next.said) put(views.get(view)!, { ...note(next.said), warn: false });
    },
    Unqueue: async (_view: string, _id: string) => null,
    SteerQueued: async (_view: string) => {},
    // Going back: the message and everything after it leave the conversation.
    Rewind: async (view: string, item: string, way: string) => {
      const session = views.get(view);
      if (!session) throw new Error("this conversation is no longer open: open the session again");
      const all = talk(session).items;
      const at = all.findIndex((one) => one.id === item);
      if (way !== "code" && at >= 0) {
        all.splice(at);
        for (const [open, of] of views) if (of === session) void Events.Emit(RelayChatUpdated, { view: open, updates: [{ snapshot: structuredClone({ commands: offered[host.provider(session)] ?? [], modes: modes(session), around: around(host.provider(session)), items: all, state: talk(session).state }) }], problem: "" });
      }
    },
    // The person's own shell command, shown with what it printed.
    Shell: async (view: string, command: string) => {
      const session = views.get(view);
      if (!session) throw new Error("this conversation is no longer open: open the session again");
      put(session, { id: fresh("shell"), kind: "tool", text: "", done: true, atMs: Date.now(), tool: { verb: "!", title: command, output: command.startsWith("git status") ? "On branch feat/session-recovery\nnothing to commit, working tree clean" : "ok", diff: "", added: 0, removed: 0, status: "ok" } });
    },
    // The person's pick of a mode. The stand-in takes it and says so, as a provider does.
    Mode: async (view: string, mode: string) => {
      const session = views.get(view);
      if (!session) throw new Error("this conversation is no longer open: open the session again");
      const now = modes(session);
      const next = now.cycle?.includes(mode) && !now.options.some((m) => m.id === mode)
        ? { ...now, at: mode, atLabel: mode === "plan" ? "Plan mode" : undefined }
        : { ...now, current: mode };
      moded.set(session, next);
      for (const [open, of] of views) if (of === session) void Events.Emit(RelayChatUpdated, { view: open, updates: [{ modes: structuredClone(next) }], problem: "" });
    },
    Open: (session: string) => {
      if (!host.live(session)) return Promise.reject(new Error("this session's program is not running"));
      const view = "v" + ++opened;
      views.set(view, session);
      if (session === "a1b2c3d4e5f60007" && !started.has(session)) {
        started.add(session);
        regression(session);
      }
      const { items, state: now } = talk(session);
      setTimeout(() => void Events.Emit(RelayChatUpdated, { view, updates: [{ snapshot: structuredClone({ commands: offered[host.provider(session)] ?? [], modes: modes(session), around: around(host.provider(session), modes(session).options.find((m) => m.id === modes(session).current)?.hint), items, state: now }) }], problem: "" }), 30);
      return new Promise<string>((resolve) => setTimeout(() => resolve(view), 20));
    },
    Send: async (view: string, text: string) => {
      const session = views.get(view);
      if (!session) throw new Error("this conversation is no longer open: open the session again");
      put(session, { id: fresh("user"), kind: "user", text, done: true, atMs: Date.now() });
      // A provider that is busy keeps the message for its next turn.
      if (talk(session).state.status === "working" || talk(session).state.status === "blocked") return;
      work(session);
      write(session, "thinking", "This follows from the work so far, so nothing has to be read again before answering.", () =>
        write(session, "text", "Noted. I'll take that next:\n\n> " + text.split("\n")[0] + "\n\nThe change stays small, and I'll run the tests for `internal/session` before saying it is done.", () => finish(session)),
      );
    },
    // A provider's own command. A picker's choice is taken at once, and anything else starts a turn.
    Slash: async (view: string, name: string, args: string) => {
      const session = views.get(view);
      if (!session) throw new Error("this conversation is no longer open: open the session again");
      const command = (offered[host.provider(session)] ?? []).find((one) => one.name === name);
      if (!command) throw new Error("/" + name + " is unavailable in this session");
      const line = ("/" + name + " " + args).trim();
      if (screens[name]) {
        panel(view, { command: line, waiting: true });
        // The demo keeps the waiting line up when it is asked to.
        if (!params.has("waiting")) setTimeout(() => panels.has(view) && panel(view, { command: line, page: screens[name].first }), 120);
        return;
      }
      if (name === "persistent") {
        const on = command.description.startsWith("enable");
        command.description = (on ? "disable" : "enable") + " persistent mode";
        return put(session, { ...note("Persistent mode is " + (on ? "on" : "off") + "."), warn: false });
      }
      if (name === "tasks") {
        if (args) return put(session, { ...note(args.startsWith("stop ") ? "Claude Code stopped the task." : "Server ready on port 4173."), warn: false });
        return put(session, { id: fresh("card"), kind: "card", text: "", done: true, atMs: Date.now(), card: {
          title: "Background tasks", lead: "1 running", actions: [{ label: "Stop all tasks", command: "tasks", args: "stop-all", warn: true }],
          sections: [{ rows: [{ label: "Run the frontend preview", value: "local_bash", taskId: "preview", taskOutput: true }] }],
        } });
      }
      if (name === "mcp") {
        if (args) return put(session, { ...note("Updated MCP server (" + args + ")."), warn: false });
        return put(session, { id: fresh("card"), kind: "card", text: "", done: true, atMs: Date.now(), card: {
          title: "Manage MCP servers", lead: "2 servers",
          sections: [{ rows: [
            { label: "docs", value: "✔ connected", note: "http · user settings", actions: [{ label: "Reconnect", command: "mcp", args: "reconnect docs" }, { label: "Disable", command: "mcp", args: "disable docs" }] },
            { label: "mail", value: "△ needs authentication", note: "http · project settings", warn: true, actions: [{ label: "Authenticate", command: "mcp", args: "auth mail" }] },
          ] }],
        } });
      }
      if (command.choices?.length || name === "status") {
        if (command.choices?.length) command.current = args;
        if (name === "status") {
          // The provider's own status panel, laid out as a card.
          return put(session, { id: fresh("card"), kind: "card", text: "", done: true, atMs: Date.now(), card: { title: "Status", sections: [
            { title: "Session", rows: [{ label: "Version", value: "2.1.348" }, { label: "cwd", value: "/Users/sam/Developer/relay" }, { label: "Login method", value: "Claude Max account" }] },
            { title: "Environment", rows: [{ label: "Model", value: "claude-opus-5-5" }, { label: "MCP servers", value: "2 connected · /mcp" }, { label: "Setting sources", value: "User settings" }] },
          ] } });
        }
        return put(session, { ...note("Set the " + name + " to " + args + "."), warn: false });
      }
      put(session, { id: fresh("user"), kind: "user", text: line, done: true, atMs: Date.now() });
      if (talk(session).state.status === "working" || talk(session).state.status === "blocked") return;
      work(session);
      write(session, "text", "Running `" + line + "` on the work so far.", () => finish(session));
    },
    SetGoal: async (view: string, goal: string) => {
      await service.Slash(view, "goal", goal);
      host.goal(views.get(view)!, goal);
    },
    SendDraft: async (view: string, draft: { text: string; attachments: { name: string }[]; steer: boolean }) => {
      const input = [draft.text, ...draft.attachments.map((file) => "[" + file.name + "]")].filter(Boolean).join("\n");
      await service.Send(view, input);
    },
    Answer: async (view: string, id: string, option: string, answers: Record<string, string[]>, text: string) => {
      const session = views.get(view);
      const item = session && talk(session).items.find((one) => one.id === id);
      if (!session || !item?.ask || item.ask.answer) throw new Error("that is not something the provider asked");
      const ask = { ...item.ask, answer: answered(item.ask, option, answers, text) };
      put(session, { ...item, ask, done: true });
      work(session);
      if (ask.kind === "question") {
        const closing = option === "deny" ? "I'll use local time and show the time left, which is what the sidebar already does. Say so if you want it another way." : `Reset times will show as: ${ask.answer}. I'll format them where the usage page draws each limit.`;
        return write(session, "text", closing, () => finish(session));
      }
      if (option === "deny") return write(session, "text", "I'll leave the stash where it is. The fix and its test are ready to review.", () => finish(session));
      run(session, ask.detail, ["Dropped refs/stash@{0} (4be1c7a9d2e35f6081b7a4c3e9d2f1a06b5c8e73)"], 500, () =>
        write(session, "text", "The stash is gone. The fix and its test are ready to review.", () => finish(session)),
      );
    },
    Stop: async (view: string) => {
      const session = views.get(view);
      if (!session) throw new Error("this conversation is no longer open: open the session again");
      for (const timer of turns.get(session) ?? []) clearTimeout(timer);
      turns.delete(session);
      for (const item of talk(session).items) {
        if (item.done) continue;
        put(session, { ...item, done: true, tool: item.tool && { ...item.tool, status: "failed" }, ask: item.ask && { ...item.ask, answer: "No longer needed" }, tookMs: item.kind === "thinking" ? Date.now() - item.atMs : undefined });
      }
      put(session, note("Stopped."));
      finish(session);
    },
    Close: async (view: string) => {
      views.delete(view);
    },
    CanCapture: async () => false,
    CaptureScreenshot: async () => ({ canceled: true }),
    PasteFiles: async () => ({}),
    TakeDrop: async () => ({}),
    AttachBytes: async (_box: unknown, name: string, data: string) => ({ attachments: [attached(name, data)] }),
    // The page's own file dialog takes the place of the system's.
    ChooseFiles: () => new Promise<{ attachments?: ReturnType<typeof attached>[] }>((resolve) => {
      const input = document.createElement("input");
      input.type = "file";
      input.multiple = true;
      input.oncancel = () => resolve({});
      input.onchange = async () => resolve({ attachments: await Promise.all([...(input.files ?? [])].map(async (file) =>
        attached(file.name, btoa(Array.from(new Uint8Array(await file.arrayBuffer()), (b) => String.fromCharCode(b)).join(""))))) });
      input.click();
    }),
  };

  return {
    service,
    // begin opens a new session's conversation with its first message, and answers it.
    begin(session: string, prompt: string) {
      talks[session] = { state: doing("working", "", Date.now()), items: [said(prompt)] };
      write(session, "text", "I'll read the code this touches first, then say what I would change before editing anything.", () => finish(session));
    },
    // end tells every view of a session that its program has gone.
    end(session: string) {
      for (const [view, of] of views) {
        if (of !== session) continue;
        views.delete(view);
        void Events.Emit(RelayChatEnded, view);
      }
    },
  };
}
