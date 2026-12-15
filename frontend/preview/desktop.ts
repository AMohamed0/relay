// A demo backend for looking at the window in a browser: a few workspaces and
// sessions in different states, delegations with what they reported, usage
// limits, and a screen that paints a short transcript.
// It answers the same calls as the Go services and keeps everything in memory.
import { Events } from "./runtime";
import { RelayInboxChanged, RelayScreenPainted, RelaySessionChanged } from "./events";

const minute = 60_000;
const now = Date.now();

type Session = {
  id: string; workspace: string; provider: string; title: string; model: string; effort: string; mode: string;
  createdMs: number; ended: boolean; terminal: string; live: boolean; status: string; kind: string; message: string; asks: string;
  reason: string; exitCode: number | null; signal: number | null; changedMs: number; resumable: boolean; parked?: boolean;
  parent: string; task: string; worktree: string; branch: string;
};

const session = (id: string, workspace: string, provider: string, title: string, mode: string, status: string, agoMinutes: number, more: Partial<Session> = {}): Session => ({
  id, workspace, provider, title, model: "", effort: "", mode, createdMs: now - (agoMinutes + 40) * minute, ended: false, terminal: "t" + id.slice(-1), live: true,
  status, kind: "", message: "", asks: "", reason: "", exitCode: null, signal: null, changedMs: now - agoMinutes * minute, resumable: true,
  parent: "", task: "", worktree: "", branch: "", ...more,
});

const workspaces = [
  { id: "w1", name: "Relay", path: "/Users/sam/Developer/relay", createdMs: now - 9 * 86_400_000 },
  { id: "w2", name: "Atlas", path: "/Users/sam/Developer/atlas", createdMs: now - 3 * 86_400_000 },
  { id: "w3", name: "Field notes", path: "/Users/sam/Documents/field-notes", createdMs: now - 86_400_000 },
];

let sessions: Session[] = [
  session("a1b2c3d4e5f60001", "w1", "claude", "Session recovery", "acceptEdits", "working", 2),
  session("a1b2c3d4e5f60002", "w1", "codex", "Reset timestamps", "workspace-write", "blocked", 1, { kind: "permission", asks: "git push origin feat/usage" }),
  session("a1b2c3d4e5f60003", "w1", "antigravity", "Usage adapters", "accept-edits", "done", 14, { parked: true }),
  session("a1b2c3d4e5f60004", "w2", "claude", "Import pipeline", "manual", "idle", 52),
  session("a1b2c3d4e5f60005", "w2", "codex", "Flaky upload test", "read-only", "", 96, { live: false, reason: "exited", exitCode: 0 }),
  // Delegations: each is a session of its own, started for a task of its parent.
  session("a1b2c3d4e5f60006", "w1", "codex", "Test coverage", "read-only", "done", 41, { parent: "a1b2c3d4e5f60001", task: "5c1e0a9b7d3f2e41" }),
  session("a1b2c3d4e5f60007", "w1", "claude", "Regression test", "acceptEdits", "working", 3, {
    parent: "a1b2c3d4e5f60001", task: "3f9c2a7d41b06e58", worktree: "/Users/sam/Library/Application Support/Relay/worktrees/w1/3f9c2a7d41b06e58", branch: "relay/3f9c2a7d41b06e58",
  }),
  session("a1b2c3d4e5f60008", "w2", "antigravity", "Map the CSV columns", "plan", "idle", 4, { parent: "a1b2c3d4e5f60004", task: "9a4d6c1b8e2f7035" }),
  session("a1b2c3d4e5f60009", "w2", "codex", "Profile the importer", "read-only", "", 26, { parent: "a1b2c3d4e5f60004", task: "e7b3f0a2c5d81964", live: false, reason: "exited", exitCode: 0 }),
];

type Task = { id: string; parent: string; text: string; provider: string; writes: boolean; state: string; worker: string; createdMs: number };

let tasks: Task[] = [
  { id: "5c1e0a9b7d3f2e41", parent: "a1b2c3d4e5f60001", provider: "codex", writes: false, state: "completed", worker: "a1b2c3d4e5f60006", createdMs: now - 48 * minute,
    text: "Check whether the reconnect test covers simultaneous connections. Report any missing case." },
  { id: "3f9c2a7d41b06e58", parent: "a1b2c3d4e5f60001", provider: "claude", writes: true, state: "running", worker: "a1b2c3d4e5f60007", createdMs: now - 3 * minute,
    text: "Add a regression test for attaching twice. It passes when go test -race ./internal/session/ is green." },
  { id: "9a4d6c1b8e2f7035", parent: "a1b2c3d4e5f60004", provider: "antigravity", writes: false, state: "awaiting_input", worker: "a1b2c3d4e5f60008", createdMs: now - 19 * minute,
    text: "Map the CSV columns of the sample export to the import schema. List every column that has no match." },
  { id: "e7b3f0a2c5d81964", parent: "a1b2c3d4e5f60004", provider: "codex", writes: false, state: "failed", worker: "a1b2c3d4e5f60009", createdMs: now - 37 * minute,
    text: "Profile the importer on the large fixture and report the three slowest steps." },
];

type Item = { id: number; kind: string; text: string; task: string; attempt: string; read: boolean; createdMs: number };

// Each report names the session that made it, so one from an earlier attempt keeps its worker.
let reports: Item[] = [
  { id: 1, kind: "result", task: "5c1e0a9b7d3f2e41", attempt: "a1b2c3d4e5f60006", read: true, createdMs: now - 41 * minute,
    text: "The current test covers sequential reconnects only. Add a parallel attach test and run it with the Go race detector." },
  { id: 2, kind: "failure", task: "e7b3f0a2c5d81964", attempt: "a1b2c3d4e5f60009", read: false, createdMs: now - 26 * minute,
    text: "The profiler needs the fixture at testdata/large.csv, which is not in the repository." },
  { id: 3, kind: "question", task: "9a4d6c1b8e2f7035", attempt: "a1b2c3d4e5f60008", read: false, createdMs: now - 4 * minute,
    text: "Should rows with an empty customer ID be skipped or reported? The sample file has 14 of them." },
];

const providers = [
  { id: "claude", name: "Claude Code", installed: true, modes: [{ id: "manual", label: "Ask before edits" }, { id: "acceptEdits", label: "Accept edits" }, { id: "plan", label: "Plan only" }, { id: "auto", label: "Auto" }],
    models: [{ id: "opus", name: "Opus" }, { id: "sonnet", name: "Sonnet" }, { id: "haiku", name: "Haiku" }], efforts: ["low", "medium", "high"], reports: "", hooksFile: "" },
  { id: "codex", name: "Codex", installed: true, modes: [{ id: "read-only", label: "Read only" }, { id: "workspace-write", label: "Write in workspace" }],
    models: [{ id: "astra", name: "Astra" }, { id: "luna", name: "Luna" }], efforts: ["low", "medium", "high"], reports: "", hooksFile: "" },
  { id: "antigravity", name: "Antigravity", installed: true, modes: [{ id: "plan", label: "Plan only" }, { id: "accept-edits", label: "Accept edits" }, { id: "auto", label: "Auto" }],
    models: [{ id: "neon", name: "Gemini 4 Neon" }], efforts: [], reports: "missing", hooksFile: "/Users/sam/.gemini/config/hooks.json" },
];

const repos: Record<string, { repository: boolean; branch: string; files: { path: string; kind: string; added: number; removed: number }[] }> = {
  w1: { repository: true, branch: "feat/session-recovery", files: [
    { path: "internal/session/session.go", kind: "modified", added: 9, removed: 1 },
    { path: "internal/session/session_test.go", kind: "modified", added: 32, removed: 0 },
    { path: "docs/recovery.md", kind: "untracked", added: 18, removed: 0 },
  ] },
  w2: { repository: true, branch: "main", files: [] },
  w3: { repository: false, branch: "", files: [] },
};

const diff = [
  { kind: "hunk", old: 0, new: 0, text: "@@ -41,6 +41,9 @@ func (s *Session) Attach() error {" },
  { kind: "context", old: 41, new: 41, text: "func (s *Session) Attach() error {" },
  { kind: "minus", old: 42, new: 0, text: "\treturn s.subscribe()" },
  { kind: "plus", old: 0, new: 42, text: "\ts.mu.Lock()" },
  { kind: "plus", old: 0, new: 43, text: "\tdefer s.mu.Unlock()" },
  { kind: "plus", old: 0, new: 44, text: "\tif s.attached {" },
  { kind: "plus", old: 0, new: 45, text: "\t\treturn nil" },
  { kind: "plus", old: 0, new: 46, text: "\t}" },
  { kind: "plus", old: 0, new: 47, text: "\ts.attached = true" },
  { kind: "plus", old: 0, new: 48, text: "\treturn s.subscribe()" },
  { kind: "context", old: 43, new: 49, text: "}" },
];

// What a provider's own screen might show, with the colours a terminal would use.
const transcripts: Record<string, string> = {
  claude: [
    "\x1b[2m╭──────────────────────────────────────────────╮\x1b[0m",
    "\x1b[2m│\x1b[0m \x1b[38;5;209m✻\x1b[0m Claude Code                                \x1b[2m│\x1b[0m",
    "\x1b[2m│\x1b[0m   \x1b[2m~/Developer/relay · feat/session-recovery\x1b[0m  \x1b[2m│\x1b[0m",
    "\x1b[2m╰──────────────────────────────────────────────╯\x1b[0m",
    "",
    "\x1b[2m>\x1b[0m Make reattach safe when two windows open the same session.",
    "",
    "\x1b[32m●\x1b[0m I'll guard Attach with the session mutex, then cover it with a test.",
    "",
    "\x1b[32m●\x1b[0m \x1b[1mUpdate\x1b[0m(internal/session/session.go)",
    "  \x1b[2m⎿\x1b[0m  Updated with \x1b[32m9 additions\x1b[0m and \x1b[31m1 removal\x1b[0m",
    "",
    "\x1b[32m●\x1b[0m \x1b[1mBash\x1b[0m(go test -race ./internal/session/)",
    "  \x1b[2m⎿\x1b[0m  ok   relay/internal/session  1.284s",
    "",
    "\x1b[38;5;209m✳\x1b[0m Checking simultaneous connections… \x1b[2m(38s · esc to interrupt)\x1b[0m",
    "",
  ].join("\r\n"),
  codex: [
    "\x1b[1m>_ OpenAI Codex\x1b[0m \x1b[2m(v0.177.4)\x1b[0m",
    "\x1b[2m   ~/Developer/relay\x1b[0m",
    "",
    "\x1b[2m›\x1b[0m Push the timestamp fix so CI can run it.",
    "",
    "\x1b[2m•\x1b[0m I'll push the branch now.",
    "",
    "  \x1b[1mWould you like to run the following command?\x1b[0m",
    "  \x1b[2mReason:\x1b[0m push the fix to the remote branch",
    "",
    "  \x1b[36m$ git push origin feat/usage\x1b[0m",
    "",
    "\x1b[36m› 1. Yes, proceed (y)\x1b[0m",
    "  2. Yes, and don't ask again for this command (p)",
    "  3. No, and tell Codex what to do differently (esc)",
    "",
  ].join("\r\n"),
  antigravity: [
    "\x1b[1mAntigravity CLI\x1b[0m \x1b[2m1.5.30 · Gemini 4 Neon (High)\x1b[0m",
    "\x1b[2m~/Developer/relay\x1b[0m",
    "",
    "\x1b[2m>\x1b[0m Add a reader for the weekly limit.",
    "",
    "\x1b[32m●\x1b[0m Ran (go test ./internal/usage/)",
    "  ok   relay/internal/usage  0.412s",
    "",
    "  The weekly limit is read and stored. All tests pass.",
    "",
  ].join("\r\n"),
};

const later = <T,>(value: T): Promise<T> => new Promise((resolve) => setTimeout(() => resolve(structuredClone(value)), 20));
const find = (id: string) => sessions.find((one) => one.id === id)!;
const change = (id: string, patch: Partial<Session>) => {
  sessions = sessions.map((one) => (one.id === id ? { ...one, ...patch, changedMs: Date.now() } : one));
  void Events.Emit(RelaySessionChanged, structuredClone(find(id)));
  return later(find(id));
};

export const Workspaces = {
  List: () => later(workspaces),
  Preview: (r: { folder: string; create: boolean; name: string }) => {
    const folder = r.folder.trim().replace(/\/+$/, "").replace(/^~/, "/Users/sam");
    if (!folder.startsWith("/")) return later({ path: "", name: "", problem: "Use an absolute folder path starting with ~/ or /." });
    if (r.create && (!r.name.trim() || /[/:]/.test(r.name))) return later({ path: "", name: "", problem: "Use a name without slashes or colons." });
    const name = r.create ? r.name.trim() : folder.split("/").at(-1)!;
    return later({ path: r.create ? folder + "/" + name : folder, name, problem: "" });
  },
  Add: async (r: { folder: string; create: boolean; name: string }) => {
    const preview = await Workspaces.Preview(r);
    if (preview.problem) throw new Error(preview.problem);
    const made = { id: "w" + (workspaces.length + 1), name: preview.name, path: preview.path, createdMs: Date.now() };
    workspaces.push(made);
    repos[made.id] = { repository: false, branch: "", files: [] };
    return later(made);
  },
  Remove: (id: string) => {
    if (sessions.some((one) => one.workspace === id && !one.ended)) return Promise.reject(new Error("End this workspace's sessions first. Relay never stops a program you did not ask it to stop."));
    workspaces.splice(workspaces.findIndex((one) => one.id === id), 1);
    return later(undefined);
  },
  ChooseFolder: () => later("/Users/sam/Developer/atlas"),
  Reveal: (_id: string, _task: string) => later(undefined),
};

export const Sessions = {
  List: () => later(sessions),
  Start: (r: { workspace: string; provider: string; title: string; mode: string; model: string; effort: string }) => {
    const made = { ...session("a1b2c3d4e5f6000" + (sessions.length + 1), r.workspace, r.provider, r.title, r.mode, "working", 0), model: r.model, effort: r.effort };
    sessions = [...sessions, made];
    return later(made);
  },
  Resume: (id: string) => change(id, { live: true, status: "idle", exitCode: null, reason: "" }),
  Restart: (id: string) => change(id, { live: true, status: "idle", exitCode: null, reason: "" }),
  End: (id: string) => change(id, { ended: true, live: false }),
  Rename: (id: string, title: string) => change(id, { title }),
  Send: (id: string, _text: string) => change(id, { status: "working" }).then(() => undefined),
};

export const Providers = {
  List: () => later(providers),
  ConnectAntigravity: () => {
    providers[2].reports = "ready";
    return later(providers);
  },
  DisconnectAntigravity: () => {
    providers[2].reports = "missing";
    return later(providers);
  },
};

// The address can ask for a window nothing was delegated in yet: add #empty.
if (location.hash === "#empty") {
  sessions = sessions.filter((one) => !one.parent);
  tasks = [];
  reports = [];
}

const told = () => void Events.Emit(RelayInboxChanged);
const hex = () => Array.from(crypto.getRandomValues(new Uint8Array(8)), (byte) => byte.toString(16).padStart(2, "0")).join("");
// The modes a worker starts in when its task reads or writes, as Go picks them.
const workerModes: Record<string, [string, string]> = { claude: ["plan", "acceptEdits"], codex: ["read-only", "workspace-write"], antigravity: ["plan", "accept-edits"] };

// employ starts a worker session on a task and returns it.
function employ(task: Task, title: string): Promise<Session> {
  const parent = find(task.parent);
  const tree = task.writes ? { worktree: "/Users/sam/Library/Application Support/Relay/worktrees/" + parent.workspace + "/" + task.id, branch: "relay/" + task.id } : {};
  const worker = session(hex(), parent.workspace, task.provider, title, workerModes[task.provider][Number(task.writes)], "working", 0, { parent: parent.id, task: task.id, ...tree });
  sessions = [...sessions, worker];
  task.worker = worker.id;
  task.state = "running";
  told();
  return later(worker);
}

let proposals = [
  { id: 1, parent: "a1b2c3d4e5f60001", provider: "codex", title: "Check the reconnect test", text: "Check whether the reconnect test covers simultaneous connections. Report any missing case.", writes: false, mode: "", createdMs: now - 2 * minute },
];

export const Tasks = {
  Proposals: () => later(proposals),
  Approve: (id: number) => {
    const asked = proposals.find((p) => p.id === id)!;
    proposals = proposals.filter((p) => p.id !== id);
    void Events.Emit(RelayInboxChanged);
    return Sessions.Start({ workspace: find(asked.parent).workspace, provider: asked.provider, title: asked.title, mode: "read-only" });
  },
  Decline: (id: number) => {
    proposals = proposals.filter((p) => p.id !== id);
    void Events.Emit(RelayInboxChanged);
    return later(undefined);
  },
  Delegate: (r: { session: string; provider: string; task: string; writes: boolean; model: string; effort: string }) => {
    const text = r.task.trim();
    if (!text) return Promise.reject(new Error("Describe the task first."));
    if (find(r.session).parent) return Promise.reject(new Error("A delegated session cannot delegate further."));
    if (r.writes && !repos[find(r.session).workspace]?.repository) {
      return Promise.reject(new Error("This workspace is not a Git repository, so a task that writes cannot have a worktree of its own. Delegate it read-only, or run git init in the folder first."));
    }
    const task: Task = { id: hex(), parent: r.session, provider: r.provider, text, writes: r.writes, state: "queued", worker: "", createdMs: Date.now() };
    tasks = [...tasks, task];
    const line = text.split("\n")[0];
    return employ(task, line.length > 60 ? line.slice(0, 59).trim() + "…" : line);
  },
  Retry: (id: string) => {
    const task = tasks.find((one) => one.id === id)!;
    const earlier = find(task.worker);
    if (earlier.live) return Promise.reject(new Error("The task's worker is still running. End its session, then retry."));
    return employ(task, earlier.title);
  },
  Delegated: (parent: string) => later(tasks.filter((one) => one.parent === parent)),
  Inbox: () =>
    later(
      reports
        .map(({ attempt, ...item }) => {
          const task = tasks.find((one) => one.id === item.task)!;
          return { ...item, taskText: task.text, worker: attempt, provider: task.provider, parent: task.parent, retry: item.kind === "failure" && task.state === "failed" && task.worker === attempt };
        })
        .reverse(),
    ),
  MarkRead: (id: number) => {
    reports = reports.map((one) => (one.id === id ? { ...one, read: true } : one));
    told();
    return later(undefined);
  },
  MarkAllRead: () => {
    reports = reports.map((one) => ({ ...one, read: true }));
    told();
    return later(undefined);
  },
};

export const Repositories = {
  PullRequest: (workspace: string, task: string) => {
    if (preferences.githubMode === "off") return later({ pull: null, problem: "GitHub access is off. Turn it on in Settings to see pull requests." });
    if (workspace === "w2") return later({ pull: null, problem: "GitHub did not answer. Check the connection, then try again." });
    if (workspace === "w1" && !task) {
      return later({
        pull: {
          number: 42, title: "Recover sessions across window restarts", draft: false, review: "APPROVED", mergeable: "MERGEABLE",
          url: "https://github.com/AMohamed0/relay/pull/42", passing: 2, pending: 1, failing: 0, total: 3,
          checks: [
            { name: "Go tests", state: "SUCCESS", url: "https://github.com/AMohamed0/relay/actions/runs/1" },
            { name: "Lint", state: "SUCCESS", url: "https://github.com/AMohamed0/relay/actions/runs/1" },
            { name: "Window tests", state: "IN_PROGRESS", url: "" },
          ],
        },
        problem: "",
      });
    }
    return later({ pull: null, problem: "" });
  },
  Status: (workspace: string) => later(repos[workspace] ?? { repository: false, branch: "", files: [] }),
  Diff: (_workspace: string, _path: string) => later(diff),
};

let views = 0;
export const Screens = {
  Open: (id: string, _cols: number, _rows: number) => {
    const view = "v" + ++views;
    const text = transcripts[find(id).provider] ?? "";
    setTimeout(() => void Events.Emit(RelayScreenPainted, { view, data: btoa(unescape(encodeURIComponent(text))) }), 40);
    return later(view);
  },
  Type: (_view: string, _keys: string) => later(undefined),
  Resize: (_view: string, _cols: number, _rows: number) => later(undefined),
  Focus: (_view: string, _focused: boolean) => later(undefined),
  Shown: (_view: string, _bytes: number) => later(undefined),
  Close: (_view: string) => later(undefined),
};

const chip = (name: string, provider: string, left: number, next = false) => ({ name, provider, next, known: true, left, low: left <= 10 && left > 0, blocked: left <= 0 });
export const Autopilot = {
  Routes: () =>
    later([
      { role: "Plan", hint: "Splits a goal into features and marks the easy ones and the very hard ones.", models: [chip("Fable", "claude", 64, true), chip("Astra", "codex", 78)] },
      { role: "Hard", hint: "Only when the work is very difficult and time consuming.", models: [chip("Fable", "claude", 64, true), chip("Astra", "codex", 78)] },
      { role: "Feature", hint: "One feature goes to one model. The next feature is delegated again, on its own.", models: [chip("Neon", "antigravity", 62, true), chip("Opus", "claude", 64), chip("Sol", "codex", 78)] },
      { role: "Quick", hint: "Only when the goal is defined and the task is easy and simple. Medium thinking, never low.", models: [chip("Haiku", "claude", 64, true), chip("Luna", "codex", 78), chip("Terra", "codex", 78), chip("Hydrogen", "antigravity", 62)] },
      { role: "Review", hint: "Never the model that wrote the change.", models: [chip("Astra", "codex", 78, true), chip("Fable", "claude", 64)] },
    ]),
  Set: (workspace: string, on: boolean) => {
    const one = workspaces.find((w) => w.id === workspace)!;
    Object.assign(one, { autopilot: on });
    return later(one);
  },
  Steps: (_workspace: string) =>
    later([
      { kind: "feature", text: '"Session recovery" went to Neon, alone', atMs: now - 44 * minute },
      { kind: "quick", text: '"Fix the reset label" went to Luna', atMs: now - 44 * minute },
      { kind: "review", text: "Astra checked Neon's change. No findings", atMs: now - 22 * minute },
    ]),
};

// Usage limits, worded as Go words them. The address chooses what to look at:
// ?usage=blocked for a used-up week, ?usage=groups for a provider with model
// groups beside readings that cannot be acted on, ?usage=none for nothing read.
type Limit = {
  key: string; group: string; label: string; title: string; left: string; verified: boolean; meter: boolean; fill: number;
  state: string; role: string; tone: string; reset: string; note: string; read: string; source: string;
};
type Allowance = {
  provider: string; name: string; group: string; known: boolean; state: string; left: string; percent: number; limit: string; label: string;
  blocked: boolean; tone: string; why: string; read: string; limits: Limit[];
};

const sources: Record<string, string> = { claude: "Status line", codex: "App server", antigravity: "CLI" };
const names: Record<string, string> = { claude: "Claude Code", codex: "Codex", antigravity: "Antigravity" };

// row is one limit that can be acted on: a verified percentage read just now.
const row = (provider: string, key: "5h" | "week", fill: number, reset: string, role = "", tone = "", group = ""): Limit => ({
  key, group, label: key === "5h" ? "5-hour" : "Week", title: (group ? group + " · " : "") + (key === "5h" ? "5-hour window" : "Weekly limit"),
  left: fill + "%", verified: true, meter: true, fill, state: fill === 0 ? "Exhausted" : fill <= 5 ? "Prepare handoff" : fill <= 10 ? "Low" : "Available",
  role, tone, reset, note: role === "On hold" ? "on hold" : reset.toLowerCase(), read: "just now", source: sources[provider],
});

// standing is an allowance with a limit in charge, the one whose role says so.
const standing = (provider: string, why: string, limits: Limit[], group = ""): Allowance => {
  const charge = limits.find((one) => one.role === "In charge") ?? limits.find((one) => one.role === "Blocking")!;
  const blocked = charge.role === "Blocking";
  return {
    provider, name: names[provider], group, known: true, state: charge.state, left: charge.left, percent: charge.fill,
    limit: charge.key === "5h" ? "5-hour window" : "Weekly limit", label: charge.label, blocked, tone: blocked ? "blocked" : charge.tone, why, read: "Read just now", limits,
  };
};

const unknown = (provider: string, why: string, limits: Limit[] = [], group = ""): Allowance => ({
  provider, name: names[provider], group, known: false, state: "Unknown", left: "", percent: 0, limit: "", label: "", blocked: false, tone: "", why,
  read: limits.length ? "Last read 25m ago" : "", limits,
});

const codexClear = standing("codex", "The weekly limit is in charge: it has the least left.", [row("codex", "5h", 78, "2h 45m"), row("codex", "week", 58, "5d 16h", "In charge")]);
const antigravityClear = standing("antigravity", "The 5-hour window is in charge: it has the least left.", [row("antigravity", "5h", 62, "2h 10m", "In charge"), row("antigravity", "week", 72, "3d 6h")]);

const cases: Record<string, Allowance[]> = {
  low: [
    standing("claude", "The 5-hour window is in charge and almost used up.", [row("claude", "5h", 5, "1h 34m", "In charge", "low"), row("claude", "week", 41, "2d 4h")]),
    codexClear,
    antigravityClear,
  ],
  blocked: [
    standing("claude", "Blocked by the weekly limit. It resets in 2d 4h. The 5-hour window still has 62%, but it cannot be used.", [row("claude", "5h", 62, "1h 34m", "On hold", "hold"), row("claude", "week", 0, "2d 4h", "Blocking", "hit")]),
    codexClear,
    antigravityClear,
  ],
  groups: [
    unknown("claude", "No reading yet. Claude Code reports its limits after its first answer in a session."),
    unknown("codex", "No current reading. Relay does not act on readings that are stale, expired or not percentages.", [
      { ...row("codex", "5h", 3, "2h 45m", "Stale", "off"), state: "Stale", note: "stale", read: "25m ago" },
      { ...row("codex", "week", 0, "Passed", "Expired", "off"), state: "Expired", left: "", meter: false, note: "expired", read: "25m ago" },
      { ...row("codex", "5h", 0, "Unknown", "Count only", "off"), key: "requests", label: "Requests", title: "Requests limit", left: "250", verified: false, meter: false, state: "Count", note: "count only", read: "25m ago" },
    ]),
    standing("antigravity", "The weekly limit is in charge: it has the least left.", [row("antigravity", "5h", 96, "4h 2m", "", "", "Gemini Models"), row("antigravity", "week", 25, "3d 16h", "In charge", "", "Gemini Models")], "Gemini Models"),
    standing("antigravity", "The weekly limit is in charge: no limit has less left.", [row("antigravity", "5h", 100, "Unknown", "", "", "Claude and GPT models"), row("antigravity", "week", 100, "Unknown", "In charge", "", "Claude and GPT models")], "Claude and GPT models"),
  ],
  none: [
    unknown("claude", "No reading yet. Claude Code reports its limits after its first answer in a session."),
    unknown("codex", "Relay could not read Codex's limits. It asks again every 5 minutes."),
    unknown("antigravity", "Antigravity is not installed on this Mac."),
  ],
};
const showing = new URLSearchParams(location.search).get("usage") ?? "low";
const allowances = cases[showing] ?? cases.low;

// How each limit moved, a reading every quarter of an hour or every day. A
// reset is where a line starts afresh.
const hours = [
  [48, 44, 39, 38, 33, 27, 22, 99, 98, 89, 77, 67, 57, 51, 40, 36, 28, 22, 17, 9, 5],
  [29, 27, 26, 22, 21, 19, 16, 14, 13, 13, 10, 100, 98, 95, 94, 94, 91, 87, 84, 80, 78],
  [39, 36, 30, 26, 23, 21, 20, 17, 14, 100, 99, 97, 96, 94, 90, 85, 80, 70, 69, 66, 62],
];
const weeks = [[98, 92, 84, 74, 71, 65, 55, 41], [94, 91, 84, 81, 80, 66, 63, 58], [100, 97, 89, 86, 81, 80, 76, 72]];
const resets = [7, 11, 9];

const history = (key: string) => {
  const week = key === "week";
  const samples = week ? weeks : hours;
  const count = samples[0].length;
  const clock = (ago: number) => new Date(Date.now() - ago * 900_000).toTimeString().slice(0, 5);
  const day = (ago: number) => new Date(Date.now() - ago * 86_400_000).toLocaleDateString("en-GB", { weekday: "short" });
  const times = samples[0].map((_, i) => (i === count - 1 ? (week ? "Today" : "Now") : week ? (i === 0 ? "7 days ago" : day(count - 1 - i)) : clock(count - 1 - i)));
  // Each line ends at what its allowance shows now, so the chart and the cards agree.
  const fall = (from: number, to: number, n: number) => Array.from({ length: n }, (_, i) => Math.round(from - (from - to) * Math.pow(i / (n - 1), 1.3)));
  const lines = allowances.flatMap((one) => {
    const at = ["claude", "codex", "antigravity"].indexOf(one.provider);
    const now = one.limits.find((limit) => limit.key === key && limit.group === one.group);
    if (!now) return [];
    let values: (number | null)[] = samples[at];
    if (!now.meter || now.tone === "off") values = values.map(() => null);
    else if (now.fill === 100) values = values.map(() => 100);
    else if (now.fill !== values[count - 1]) values = week ? fall(samples[at][0], now.fill, count) : samples[at].slice(0, resets[at]).concat(fall(samples[at][resets[at]], now.fill, count - resets[at]));
    const points = values.map((left, i) => ({ left, opens: !week && i === resets[at] && now.fill !== 100 }));
    return [{ provider: one.provider, name: one.name + (one.group ? " · " + one.group : ""), points }];
  });
  return { times, lines, updated: lines.length ? "Updated just now" : "" };
};

export const Usage = {
  List: () => later(allowances),
  History: (key: string) => later(history(key)),
};

// Checkpoints and handoffs. "Session recovery" has been to Codex and back,
// and "Usage adapters" was handed on, so it is parked.
const point = (number: number, provider: string, next: string, agoMinutes: number) => ({
  number, provider, assembled: false, objective: "Restore live sessions without duplicate output.", branch: "feat/session-recovery",
  decisions: "", tests: "go test -race ./internal/session passed", next, files: 2, createdMs: now - agoMinutes * minute,
});
const transfer = [
  "You are taking over work that another session started.",
  "",
  "Objective",
  "Restore live sessions without duplicate output.",
  "",
  "Branch feat/session-recovery at 3f9c2a7",
  "Changed files",
  "  internal/session/session.go        +9 -1",
  "  internal/session/session_test.go  +32 -0",
  "",
  "Checkpoint 9",
  "Tests: go test -race ./internal/session passed",
  "Next: Verify recovery after a forced exit.",
  "",
  "When you have read this, run: relay checkpoint ack 9",
].join("\n");
export const Handoffs = {
  Work: (id: string) =>
    later({
      holds: id !== "a1b2c3d4e5f60003", holder: id === "a1b2c3d4e5f60003" ? "a1b2c3d4e5f60001" : id, seen: 9, pending: 0,
      checkpoints: id === "a1b2c3d4e5f60001" || id === "a1b2c3d4e5f60003"
        ? [point(7, "claude", "Check for races during simultaneous reconnects.", 190), point(8, "codex", "Serialize the subscription during concurrent reconnects.", 120), point(9, "codex", "Verify recovery after a forced exit.", 45)]
        : [],
    }),
  Preview: (r: { session: string; provider: string }) =>
    later({ id: "h1", return: false, sender: r.session, provider: r.provider, title: find(r.session).title, text: transfer, branch: "feat/session-recovery", checkpoint: 9 }),
  PreviewReturn: (to: string) =>
    later({ id: "h2", return: true, sender: "a1b2c3d4e5f60001", provider: find(to).provider, title: find(to).title, text: transfer, branch: "feat/session-recovery", checkpoint: 9 }),
  Approve: (id: string) => (id === "h2" ? change("a1b2c3d4e5f60003", { parked: false, status: "working" }) : Sessions.Start({ workspace: "w1", provider: "codex", title: "Session recovery", mode: "workspace-write", model: "", effort: "" })),
  Acknowledge: (_session: string, _number: number) => later(undefined),
  SaveCheckpoint: (r: { session: string; objective: string; decisions: string; tests: string; next: string }) => {
    if (!r.next.trim()) return Promise.reject(new Error("Say what whoever continues should do first."));
    return later(undefined);
  },
};

// Crashes are reports Relay wrote after a crash, newest first. ?crash shows two of them.
let crashes = new URLSearchParams(location.search).has("crash")
  ? [
      { id: "c1", text: "Relay 0.2.0 quit unexpectedly while a session was attaching.\n\npanic: runtime error: invalid memory address\n\ngoroutine 42 [running]:\nrelay/internal/session.(*Session).Attach(...)", issue: "https://github.com/AMohamed0/relay/issues/new?title=Crash+while+attaching", when: "2026-12-14T09:12:00Z" },
      { id: "c2", text: "Relay 0.1.9 quit unexpectedly while a usage read was running.\n\npanic: send on closed channel\n\ngoroutine 17 [running]:\nrelay/internal/usage.(*Reader).Run(...)", issue: "https://github.com/AMohamed0/relay/issues/new?title=Crash+during+usage+read", when: "2026-12-10T18:40:00Z" },
    ]
  : [];
export const Crashes = {
  Pending: async () => structuredClone(crashes),
  Dismiss: async (id: string) => {
    crashes = crashes.filter((one) => one.id !== id);
  },
  DismissAll: async () => {
    crashes = [];
  },
  Reveal: async (_id: string) => {},
};

let preferences = { autoTitle: false, smartSummary: false, provider: "claude", useEnv: false, githubMode: "gh", githubEnv: false };
// keys says which credentials are saved in Keychain. The preview keeps them in memory.
const keys: Record<string, boolean> = { anthropic: false, openai: true, gemini: false, github: true };
export const Settings = {
  async Get() { return preferences; },
  async Save(next: typeof preferences) { preferences = next; },
  async EditKey(account: string, remove: boolean) {
    keys[account] = !remove;
    return true;
  },
  async KeyStatus() { return { ...keys }; },
  async CheckHelper(shown: typeof preferences) {
    if (!shown.autoTitle && !shown.smartSummary) throw new Error("No helper is turned on. Turn on titles or summaries first");
    if (shown.provider === "claude" || shown.provider === "codex") return "Fix the reconnect test";
    if (!shown.useEnv && !keys[shown.provider]) throw new Error("No key is saved for this helper. Set one in Keychain, or use the key from the environment.");
    return "Fix the reconnect test";
  },
  async CheckUpdate() {
    return { current: "0.2.0", latest: "0.3.0", newer: true, url: "https://github.com/AMohamed0/relay/releases/latest" };
  },
  async Version() { return "0.2.0"; },
};
