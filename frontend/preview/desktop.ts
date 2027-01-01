// A demo backend for looking at the window in a browser: a few workspaces and
// sessions in different states, each with its conversation, delegations with
// what they reported, and usage limits.
// It answers the same calls as the Go services and keeps everything in memory.
import { Events } from "./runtime";
import { RelayCompareProgress, RelayComparisonsChanged, RelayInboxChanged, RelaySessionChanged, RelayVoiceUpdated } from "./events";
import { conversations } from "./chats";
import { launch } from "./modes";
import page from "./page.html?raw";

const minute = 60_000;
const now = Date.now();

type Session = {
  id: string; workspace: string; provider: string; title: string; model: string; effort: string; mode: string;
  createdMs: number; ended: boolean; terminal: string; live: boolean; status: string; kind: string; message: string; asks: string; background: boolean;
  reason: string; exitCode: number | null; signal: number | null; changedMs: number; usedMs: number; resumable: boolean; parked?: boolean; legacy?: boolean;
  parent: string; task: string; worktree: string; branch: string; version: string; update: string;
  spent: { inputTokens: number; outputTokens: number; costUsd: number; turns: number; tokens: string; cost: string };
  pinnedMs: number; archived: boolean; goal?: GoalCheck | null;
};
type GoalCheck = { goal: string; state: string; checker: string; model: string; report: string; told: boolean };

// The version of each provider's program the demo sessions run.
const toolVersions: Record<string, string> = { claude: "2.1.353", codex: "0.179.0", antigravity: "1.6.1" };
const session = (id: string, workspace: string, provider: string, title: string, mode: string, status: string, agoMinutes: number, more: Partial<Session> = {}): Session => ({
  id, workspace, provider, title, model: "", effort: "", mode, createdMs: now - (agoMinutes + 40) * minute, ended: false, terminal: "t" + id.slice(-1), live: true,
  status, kind: "", message: "", asks: "", background: false, reason: "", exitCode: null, signal: null, changedMs: now - agoMinutes * minute, usedMs: now - agoMinutes * minute, resumable: true,
  parent: "", task: "", worktree: "", branch: "", copied: false, version: toolVersions[provider] ?? "", update: "",
  spent: { inputTokens: 0, outputTokens: 0, costUsd: 0, turns: 0, tokens: "", cost: "" }, pinnedMs: 0, archived: false, ...more,
});

// "Field notes" was added and never trusted, so its New session form asks first.
const legacy = new URLSearchParams(location.search).has("legacy");
const mainView = new URLSearchParams(location.search).get("main");
const workspaces = [
  { id: "w1", name: "Relay", path: "/Users/sam/Developer/relay", createdMs: now - 9 * 86_400_000, autopilot: false, trusted: true, setup: "cd frontend && npm ci --no-audit --no-fund" },
  { id: "w2", name: "Atlas", path: "/Users/sam/Developer/atlas", createdMs: now - 3 * 86_400_000, autopilot: false, trusted: true, setup: "" },
  { id: "w3", name: "Field notes", path: "/Users/sam/Documents/field-notes", createdMs: now - 86_400_000, autopilot: false, trusted: false, setup: "" },
];

let sessions: Session[] = [
  session("a1b2c3d4e5f60001", "w1", "claude", "Session recovery", "acceptEdits", legacy ? "done" : "blocked", 2, legacy ? { legacy } : { kind: "permission", asks: "git stash drop", spent: { inputTokens: 1_840_000, outputTokens: 41_000, costUsd: 3.86, turns: 14, tokens: "1.8M in · 41K out", cost: "$3.86" } }),
  session("a1b2c3d4e5f60002", "w1", "codex", "Reset timestamps", "workspace-write", "blocked", 1, { kind: "question", asks: "Which time zone should reset times be shown in?" }),
  session("a1b2c3d4e5f60003", "w1", "antigravity", "Usage adapters", "accept-edits", "done", 14, { parked: true }),
  session("a1b2c3d4e5f60004", "w2", "claude", "Import pipeline", "manual", "working", 52, { update: "2.1.360" }),
  session("a1b2c3d4e5f60005", "w2", "codex", "Flaky upload test", "read-only", "", 96, { live: false, reason: "exited", exitCode: 0, archived: true }),
  // Delegations: each is a session of its own, started for a task of its parent.
  session("a1b2c3d4e5f60006", "w1", "codex", "Test coverage", "read-only", "done", 41, { parent: "a1b2c3d4e5f60001", task: "5c1e0a9b7d3f2e41" }),
  session("a1b2c3d4e5f60007", "w1", "claude", "Regression test", "acceptEdits", "working", 3, {
    parent: "a1b2c3d4e5f60001", task: "3f9c2a7d41b06e58", worktree: "/Users/sam/Library/Application Support/Relay/worktrees/w1/3f9c2a7d41b06e58", branch: "relay/3f9c2a7d41b06e58",
  }),
  session("a1b2c3d4e5f60008", "w2", "antigravity", "Map the CSV columns", "plan", "idle", 4, { parent: "a1b2c3d4e5f60004", task: "9a4d6c1b8e2f7035" }),
  session("a1b2c3d4e5f60009", "w2", "codex", "Profile the importer", "read-only", "", 26, { parent: "a1b2c3d4e5f60004", task: "e7b3f0a2c5d81964", live: false, reason: "exited", exitCode: 0 }),
];

// ?sessions=none, one or many shows the Home page with that many.
const crowd = new URLSearchParams(location.search).get("sessions");
if (crowd === "none") sessions = [];
if (crowd === "one") sessions = sessions.slice(5, 6).map((one) => ({ ...one, parent: "", task: "" }));
if (crowd === "many") {
  const titles = ["Tidy the settings form", "Explain the reconnect loop", "Upgrade the SQLite driver and read its changelog for anything that touches the event store", "Release notes", "Voice permissions", "Sidebar spacing", "Trim the log", "Faster search"];
  sessions = [
    ...sessions,
    session("e0a1b2c3d4e5f601", "w1", "codex", "Review: Usage adapters", "read-only", "blocked", 120, { kind: "permission", asks: "relay task findings", parent: "a1b2c3d4e5f60003", task: "e0a1b2c3d4e5f6aa" }),
    session("e0a1b2c3d4e5f602", "w1", "claude", "Security: Usage adapters", "plan", "done", 19, { parent: "a1b2c3d4e5f60003", task: "e0a1b2c3d4e5f6ab" }),
    ...titles.map((title, i) => session("d0a1b2c3d4e5f60" + i, i % 3 ? "w1" : "w2", ["claude", "codex", "antigravity"][i % 3], title, "manual", i % 4 === 1 ? "working" : i === 2 ? "error" : "done", 8 + i * 37, i === 2 ? { message: "the model is overloaded, try again in a few minutes" } : {})),
  ];
}

// ?goal=open, checking, met, missing or unchecked shows a session whose goal another model checks.
const goalView = new URLSearchParams(location.search).get("goal");
const goalReports: Record<string, string> = {
  met: "All nine endpoints under internal/api have at least one test, and each covers an error as well as a success. The suite passes. The two streaming endpoints are tested against a stand-in server.",
  missing: "Eight of nine endpoints have a test. GET /export has none: internal/api/export.go is not named in any test file.\n\nThe goal also asks for the error paths. POST /import is tested only with a valid file, so its 400 and 413 answers are never exercised. Everything else the goal asks for is there, and the suite passes.",
  unchecked: "No other tool that can check is installed with allowance left, so nothing was checked.",
};
if (goalView !== null) {
  const checking = goalView === "checking";
  const checker = checking || goalView === "met" || goalView === "missing" ? "e0a1b2c3d4e5f602" : "";
  const status = goalView === "open" || goalView === "missing" ? "working" : "done";
  sessions = [
    ...sessions,
    session("e0a1b2c3d4e5f601", "w1", "claude", "Test every endpoint", "acceptEdits", status, 2, {
      model: "claude-opus-5-5", background: checking, branch: "relay/test-every-endpoint-e0a1b2", worktree: "/Users/sam/Library/Application Support/Relay/worktrees/w1/e0a1b2c3d4e5f601",
      goal: { goal: "Every endpoint in internal/api has a test, including its error paths, and the suite passes", state: goalView, checker, model: checker && "Astra", report: goalReports[goalView] ?? "", told: goalView === "missing" },
    }),
    ...(checker ? [session(checker, "w1", "codex", "Goal check: Test every endpoint", "read-only", checking ? "working" : "done", 1, { model: "gpt-6.3-astra", parent: "e0a1b2c3d4e5f601", task: "e7c0a1b2c3d4e5f6" })] : []),
  ];
}

// ?clash shows two sessions that changed the same files.
const clashView = new URLSearchParams(location.search).has("clash");
if (clashView) {
  const folder = "/Users/sam/Library/Application Support/Relay/worktrees/w1/";
  sessions = [
    ...sessions,
    session("b7a1b2c3d4e5f601", "w1", "claude", "Back off when GitHub is slow", "acceptEdits", "done", 2, { branch: "relay/back-off-when-github-is-slow-b7a1b2", worktree: folder + "b7a1b2c3d4e5f601" }),
    session("b7a1b2c3d4e5f602", "w1", "codex", "Watch several pull requests", "workspace-write", "done", 4, { branch: "relay/watch-several-pull-requests-b7a1b2", worktree: folder + "b7a1b2c3d4e5f602" }),
  ];
}

// ?compare shows one task given to two models, with the review's pick; ?compare=reviewing shows the review still reading,
// =ready asks for one, =blocked has none to suggest, =skipped does without, =working is not that far, and =copy is a project
// without Git, where =kept has more to put in.
const compareView = new URLSearchParams(location.search).get("compare");
type Comparison = { id: string; workspace: string; first: string; second: string; reviewer: string; ready: boolean; skipped: boolean; reviewers: { provider: string; model: string; name: string }[]; note: string; pick: string; verdict: string; kept: string; createdMs: number };
let comparisons: Comparison[] = [];
const copyView = compareView === "copy" || compareView === "kept";
const offered = [
  { provider: "claude", model: "opus", name: "Opus 5.5" }, { provider: "claude", model: "haiku", name: "Haiku 5.5" },
  { provider: "codex", model: "gpt-6.2-sol", name: "GPT-6.2-Sol" }, { provider: "antigravity", model: "gemini-4-neon", name: "Gemini Neon" },
];
const tree = (workspace: string, id: string, slug: string) => ({ copied: copyView, worktree: "/Users/sam/Library/Application Support/Relay/worktrees/" + workspace + "/" + id, branch: "relay/" + slug + "-" + id.slice(0, 6) });
if (compareView !== null) {
  const reviewed = compareView === "" || compareView === "reviewing";
  const spent = (input: number, output: number, tokens: string) => ({ inputTokens: input, outputTokens: output, costUsd: 0, turns: 3, tokens, cost: "" });
  sessions = [
    ...sessions,
    session("c0a1b2c3d4e5f601", "w1", "claude", "Reattach safely · Fable 5.2", "acceptEdits", "done", 6, { model: "claude-fable-5-2", ...tree("w1", "c0a1b2c3d4e5f601", "reattach-safely"), spent: spent(612_000, 18_400, "612K in · 18K out") }),
    session("c0a1b2c3d4e5f602", "w1", "codex", "Reattach safely · GPT-6.3-Astra", "workspace-write", "done", 8, { model: "gpt-6.3-astra", ...tree("w1", "c0a1b2c3d4e5f602", "reattach-safely"), spent: { ...spent(1_080_000, 22_900, "1.1M in · 23K out"), cost: "≈$1.35–$9.56" } }),
    ...(!reviewed ? [] : [session("c0a1b2c3d4e5f603", "w1", "antigravity", "Review: Reattach safely", "plan", compareView === "reviewing" ? "working" : "done", 1, { model: "gemini-4-neon", effort: "high", spent: { ...spent(184_000, 3_100, "184K in · 3.1K out"), costUsd: 0.1995, cost: "≈$0.20" } })]),
  ];
  if (compareView === "kept") sessions = sessions.filter((one) => one.id !== "c0a1b2c3d4e5f602");
  else comparisons = [{
    id: "cmp1", workspace: "w1", first: "c0a1b2c3d4e5f601", second: "c0a1b2c3d4e5f602", reviewer: reviewed ? "c0a1b2c3d4e5f603" : "",
    ready: !reviewed && compareView !== "working", skipped: compareView === "skipped", reviewers: reviewed ? [] : offered,
    note: compareView === "blocked" ? "The models Relay would suggest are out of allowance." : "", kept: "", createdMs: now - 20 * minute,
    pick: compareView !== "" ? "" : "c0a1b2c3d4e5f601",
    verdict: compareView !== "" ? "" : "A is better: it does what the task asked, is smaller to review and is safer to merge.\n\n**What each did.** A takes the lock Attach already holds and adds one test for two windows attaching at once. B does the same, and also reworks Detach and renames two fields.\n\n**Where they differ**\n\n- A changes 42 lines in 2 files, B 100 lines in 4.\n- Both add a race test. Only A's runs under the race detector in CI.\n- B's rename of `epoch` reaches the stored session, which older sessions would not read.\n\n**Did they do what was asked?** Both fix the race. B also changes things the task didn't mention. I read both changes but could not run the tests.",
  }];
}
const sideFiles: Record<string, { path: string; kind: string; added: number; removed: number }[]> = {
  c0a1b2c3d4e5f601: [
    { path: "internal/session/attach.go", kind: "modified", added: 9, removed: 1 },
    { path: "internal/session/attach_test.go", kind: "modified", added: 32, removed: 0 },
  ],
  c0a1b2c3d4e5f602: [
    { path: "internal/session/attach.go", kind: "modified", added: 21, removed: 6 },
    { path: "internal/session/detach.go", kind: "modified", added: 40, removed: 5 },
    { path: "internal/session/session.go", kind: "modified", added: 7, removed: 1 },
    { path: "internal/session/attach_race_test.go", kind: "untracked", added: 20, removed: 0 },
  ],
};
let unplaced = compareView === "kept" ? ["internal/session/attach_test.go"] : [];
const toldComparisons = () => void Events.Emit(RelayComparisonsChanged, comparisons);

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

type Item = { id: number; kind: string; text: string; task: string; attempt: string; read: boolean; createdMs: number; cleared?: boolean };

// Each report names the session that made it, so one from an earlier attempt keeps its worker.
let reports: Item[] = [
  { id: 1, kind: "result", task: "5c1e0a9b7d3f2e41", attempt: "a1b2c3d4e5f60006", read: true, createdMs: now - 41 * minute,
    text: "The current test covers sequential reconnects only. Add a parallel attach test and run it with the Go race detector." },
  { id: 2, kind: "failure", task: "e7b3f0a2c5d81964", attempt: "a1b2c3d4e5f60009", read: false, createdMs: now - 26 * minute,
    text: "The profiler needs the fixture at testdata/large.csv, which is not in the repository." },
  { id: 3, kind: "question", task: "9a4d6c1b8e2f7035", attempt: "a1b2c3d4e5f60008", read: false, createdMs: now - 4 * minute,
    text: "Should rows with an empty customer ID be skipped or reported? The sample file has 14 of them." },
];

const model = (id: string, name: string, older = false, efforts = ["low", "medium", "high"]) => ({ id, name, exact: id, older, efforts });

// ?hooked shows Antigravity with the hook an earlier Relay left in its settings.
const providers = [
  { id: "claude", name: "Claude Code", installed: true, modes: launch.claude,
    models: [model("claude-opus-5-5", "Opus 5.5"), model("claude-fable-5-2", "Fable 5.2"), model("claude-sonnet-5-5", "Sonnet 5.5"), model("claude-haiku-5-5", "Haiku 5.5"), model("claude-fable-5-1", "Fable 5.1", true)],
    defaultModel: "Opus 5.5", efforts: ["low", "medium", "high"], hooked: false },
  { id: "codex", name: "Codex", installed: true, modes: launch.codex,
    models: [model("gpt-6.3-astra", "GPT-6.3-Astra"), model("gpt-6-luna", "GPT-6-Luna"), model("gpt-6.2-astra", "GPT-6.2-Astra", true)],
    defaultModel: "GPT-6.3-Astra", efforts: ["low", "medium", "high"], hooked: false },
  { id: "antigravity", name: "Antigravity", installed: true, modes: launch.antigravity,
    models: [model("gemini-4-neon", "Gemini Neon", false, ["low", "medium", "high", "xhigh"]), model("gemini-4-carbon", "Gemini Carbon", false, ["low", "medium", "high"]), model("gemini-pro-orchestrator", "Orchestrator (Carbon)", false, []), model("claude-opus-5-5", "Claude Opus 5.5", false, ["low", "medium", "high"])],
    defaultModel: "", efforts: ["low", "medium", "high"], hooked: new URLSearchParams(location.search).has("hooked") },
];

const repos: Record<string, { repository: boolean; branch: string; files: { path: string; kind: string; added: number; removed: number }[] }> = {
  w1: { repository: true, branch: "feat/session-recovery", files: [
    { path: ".github/workflows/ci.yml", kind: "modified", added: 10, removed: 0 },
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

const later = <T,>(value: T): Promise<T> => new Promise((resolve) => setTimeout(() => resolve(structuredClone(value)), 20));
const find = (id: string) => sessions.find((one) => one.id === id)!;
const change = (id: string, patch: Partial<Session>) => {
  sessions = sessions.map((one) => (one.id === id ? { ...one, ...patch, changedMs: Date.now() } : one));
  void Events.Emit(RelaySessionChanged, structuredClone(find(id)));
  return later(find(id));
};

export const Workspaces = {
  List: () => later(workspaces),
  SetSetup: (id: string, command: string) => {
    const one = workspaces.find((w) => w.id === id);
    if (!one) return Promise.reject(new Error("That workspace is no longer in Relay."));
    one.setup = command.trim();
    return later({ ...one });
  },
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
    const made = { id: "w" + (workspaces.length + 1), name: preview.name, path: preview.path, createdMs: Date.now(), trusted: false };
    workspaces.push(made);
    repos[made.id] = { repository: false, branch: "", files: [] };
    return later(made);
  },
  Remove: (id: string) => {
    if (sessions.some((one) => one.workspace === id && !one.ended)) return Promise.reject(new Error("End this workspace's sessions first. Relay never stops a program you did not ask it to stop."));
    workspaces.splice(workspaces.findIndex((one) => one.id === id), 1);
    return later(undefined);
  },
  Trust: (id: string) => {
    const one = workspaces.find((w) => w.id === id)!;
    one.trusted = true;
    return later(one);
  },
  ChooseFolder: () => later("/Users/sam/Developer/atlas"),
  Reveal: (_id: string, _task: string) => later(undefined),
  RevealSession: (_session: string) => later(undefined),
  HasVSCode: () => later(true),
  OpenInVSCode: (_session: string, _path: string) => later(undefined),
};

export const Sessions = {
  List: () => later(sessions),
  RemoveFolder: (_id: string, _discard: boolean) => later(undefined),
  Start: (r: { workspace: string; provider: string; title: string; mode: string; model: string; effort: string; prompt?: string; ownFolder?: boolean }) => {
    if (!workspaces.find((w) => w.id === r.workspace)?.trusted) return Promise.reject(new Error("Trust this folder before starting a session in it."));
    const id = "a1b2c3d4e5f600" + String(sessions.length + 1).padStart(2, "0");
    const slug = r.title.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "").slice(0, 40) || "session";
    const tree = r.ownFolder ? { copied: !repos[r.workspace]?.repository, worktree: "/Users/sam/Library/Application Support/Relay/worktrees/" + r.workspace + "/" + id, branch: "relay/" + slug + "-" + id.slice(0, 6) } : {};
    const made = { ...session(id, r.workspace, r.provider, r.title, r.mode, "working", 0, tree), model: r.model, effort: r.effort };
    sessions = [...sessions, made];
    if (r.prompt) chats.begin(made.id, r.prompt);
    return later(made);
  },
  Fork: (id: string) => Sessions.Start({ workspace: find(id).workspace, provider: find(id).provider, title: find(id).title + " (fork)", mode: find(id).mode, model: "", effort: "" }),
  Resume: (id: string) => change(id, { live: true, status: "idle", exitCode: null, reason: "" }),
  RecoverLegacy: (id: string, _address: string) => change(id, { legacy: false, live: true, status: "idle" }),
  Restart: (id: string) => change(id, { live: true, status: "idle", exitCode: null, reason: "" }),
  End: (id: string) => {
    chats.end(id);
    return change(id, { ended: true, live: false });
  },
  Rename: (id: string, title: string) => change(id, { title }),
  Recaps: () =>
    later(
      [
        { session: "a1b2c3d4e5f60006", said: "Only sequential reconnects are covered. Nothing attaches twice at the same moment, so I suggest one parallel attach test.", ago: 41 },
        { session: "a1b2c3d4e5f60003", said: "The adapters for all three providers read their limits the same way now.", ago: 15 },
        { session: "a1b2c3d4e5f60008", said: "The column names are mapped. Should rows with an empty customer ID be skipped or reported?", ago: 4 },
        { session: "a1b2c3d4e5f60009", said: "Needs testdata/large.csv, which is not in the repository.", ago: 26 },
        { session: "d0a1b2c3d4e5f600", said: "The form keeps its values when a save fails, and says why it failed.", ago: 8 },
        { session: "d0a1b2c3d4e5f603", said: "Drafted the notes from the 14 commits since 0.2.0. Two of them have no user-facing change, so I left those out and listed them at the end.", ago: 119 },
      ]
        .filter((one) => sessions.some((other) => other.id === one.session))
        .map(({ ago, ...one }) => ({ ...one, saidMs: now - ago * minute })),
    ),
  Showing: (_ids: string[]) => later(undefined),
  Comparisons: () => later(comparisons),
  Compare: async (r: { workspace: string; provider: string; title: string; mode: string; model: string; effort: string; prompt: string; other: { provider: string; model: string; effort: string; mode: string } }) => {
    if (r.provider === r.other.provider && r.model === r.other.model) throw new Error("Pick two different models to compare.");
    const name = (provider: string, id: string) => providers.find((p) => p.id === provider)?.models.find((m) => m.id === id)?.name ?? providers.find((p) => p.id === provider)?.defaultModel ?? provider;
    if (!repos[r.workspace]?.repository) {
      for (const text of ["Looking through the project", "Copying 1,284 files, 757 MB", "Starting " + name(r.provider, r.model), "Starting " + name(r.other.provider, r.other.model)]) {
        void Events.Emit(RelayCompareProgress, text);
        await new Promise((done) => setTimeout(done, 1500));
      }
    }
    const first = await Sessions.Start({ ...r, title: r.title + " · " + name(r.provider, r.model), ownFolder: true });
    const second = await Sessions.Start({ ...r.other, workspace: r.workspace, prompt: r.prompt, title: r.title + " · " + name(r.other.provider, r.other.model), ownFolder: true });
    const made = { id: hex(), workspace: r.workspace, first: first.id, second: second.id, reviewer: "", ready: false, skipped: false, reviewers: [], note: "", pick: "", verdict: "", kept: "", createdMs: Date.now() };
    comparisons = [made, ...comparisons];
    toldComparisons();
    return { comparison: made, first, second };
  },
  StartReview: async (id: string, provider: string, model: string) => {
    const made = await Sessions.Start({ workspace: "w1", provider, model, effort: "", mode: "plan", prompt: "", title: "Review: Reattach safely", ownFolder: false });
    comparisons = comparisons.map((one) => (one.id === id ? { ...one, reviewer: made.id, ready: false, skipped: false } : one));
    toldComparisons();
  },
  SkipReview: async (id: string, skipped: boolean) => {
    comparisons = comparisons.map((one) => (one.id === id ? { ...one, skipped } : one));
    toldComparisons();
  },
  PutChanges: async (_id: string) => {
    unplaced = [];
  },
  Keep: async (id: string, kept: string) => {
    const c = comparisons.find((one) => one.id === id);
    if (!c) throw new Error("This comparison is settled already.");
    for (const other of [c.first === kept ? c.second : c.first, c.reviewer]) if (other) await Sessions.End(other);
    comparisons = comparisons.filter((one) => one.id !== id);
    toldComparisons();
  },
  DropGoalCheck: (id: string) => change(id, { goal: null }),
  Pin: (id: string, pinned: boolean) => change(id, { pinnedMs: pinned ? Date.now() : 0 }),
  Archive: (id: string, archived: boolean) => change(id, { archived }),
  // Words are found in the demo conversations' closing lines.
  Find: (query: string) =>
    later(
      query.length < 2
        ? []
        : [
            { session: "a1b2c3d4e5f60001", who: "Claude Code", snippet: "…the reconnect test now waits for the " + query + " to settle before it reads the screen…" },
            { session: "a1b2c3d4e5f60002", who: "You", snippet: "Which " + query + " should reset times be shown in?" },
          ],
    ),
};

// The conversations live in chats.ts. They change a session's state through here, as a provider's reports do in the app.
const chats = conversations({
  live: (id) => find(id)?.live ?? false,
  provider: (id) => find(id)?.provider ?? "",
  mode: (id) => find(id)?.mode ?? "",
  state: (id, status, kind = "", asks = "") => void change(id, { status, kind, asks }),
  // A goal is met with the turn it was set in, and another model then looks for a moment.
  goal: (id, goal) => {
    const check = { goal, state: "open", checker: "", model: "", report: "", told: false };
    void change(id, { goal: check });
    const wait = setInterval(() => {
      if (find(id)?.status !== "done") return;
      clearInterval(wait);
      void change(id, { background: true, goal: { ...check, state: "checking", model: "Astra" } });
      setTimeout(() => void change(id, { background: false, goal: { ...check, state: "met", model: "Astra", report: goalReports.met } }), 4000);
    }, 200);
  },
});
export const Chats = chats.service;

export const Providers = {
  List: () => later(providers),
  CheckTools: () => later(undefined),
  // The names of the skills kept in the workspace and the home folder, as Go reads them.
  // The conversations the provider keeps for the folder, as its own /resume lists them.
  Conversations: (_workspace: string, provider: string) => later(provider === "codex"
    ? [{ id: "01900000-0000-7000-8000-000000000011", title: "Implement the brief items", updatedMs: Date.now() - 3 * 3600_000 }, { id: "01900000-0000-7000-8000-000000000012", title: "Check whether the reconnect test covers two windows", updatedMs: Date.now() - 2 * 86400_000 }]
    : [{ id: "10000000-0000-4000-8000-000000000011", title: "Port the session tests to the new host", updatedMs: Date.now() - 40 * 60_000 }, { id: "10000000-0000-4000-8000-000000000012", title: "Why does Detach lock twice?", updatedMs: Date.now() - 26 * 3600_000 }, { id: "10000000-0000-4000-8000-000000000013", title: "Add a test for a second window attaching", updatedMs: Date.now() - 6 * 86400_000 }]),
  // What was typed into the provider's own terminal before, newest first.
  History: (_workspace: string, _session: string, provider: string) => later(provider === "codex"
    ? ["Check whether the reconnect test covers two windows", "Show reset times in local time"]
    : ["Run the race detector on internal/session", "Why does Detach lock twice?", "Add a test for a second window attaching"]),
  ComposerFiles: (_workspace: string, _session: string, query: string) => later(
    ["README.md", "internal/session/session.go", "internal/session/session_test.go", "docs/recovery.md"].filter((path) => path.toLowerCase().includes(query.toLowerCase())),
  ),
  Skills: (_workspace: string, provider: string) => later(provider === "claude" ? ["docx", "release-notes", "test-plan"] : ["release-notes", "test-plan"]),
  DisconnectAntigravity: () => {
    providers[2].hooked = false;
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
        .map(({ attempt, cleared, ...item }) => {
          const task = tasks.find((one) => one.id === item.task)!;
          return { ...item, cleared, taskText: task.text, worker: attempt, provider: task.provider, parent: task.parent, retry: item.kind === "failure" && task.state === "failed" && task.worker === attempt };
        })
        .filter(({ cleared, retry }) => !cleared || retry)
        .map(({ cleared: _cleared, ...item }) => item)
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
  ClearRead: () => {
    reports = reports.map((one) => {
      const task = tasks.find((each) => each.id === one.task)!;
      const retry = one.kind === "failure" && task.state === "failed" && task.worker === one.attempt;
      return one.read && !retry ? { ...one, cleared: true } : one;
    });
    told();
    return later(undefined);
  },
  Incidents: () => later([]),
  ResumeIncident: (_id: string, _confirm: boolean) => later(sessions[0]),
  FixPRIncident: (_id: string) => later(sessions[0]),
  AddressPRFeedback: (_id: string) => later(sessions[0]),
  ResolveIncident: (_id: string) => later(undefined),
  RemoveIncidentFolder: (_id: string, _discard: boolean) => later(undefined),
  MarkIncidentRead: (_id: string) => later(undefined),
};

export const Repositories = {
  LinkPullRequest: (workspace: string, task: string) => Repositories.PullRequest(workspace, task),
  RefreshPullRequest: (workspace: string, task: string) => Repositories.PullRequest(workspace, task),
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
  SessionPullRequest: (_session: string, _refresh: boolean) => later({ pull: null, problem: "" }),
  Status: (workspace: string) => later(repos[workspace] ?? { repository: false, branch: "", files: [] }),
  Diff: (_workspace: string, _path: string) => later(diff),
  Freshen: (_workspace: string) => later(undefined),
  ChangedSince: (session: string, _sinceMs: number) =>
    later(
      session === "a1b2c3d4e5f60007" ? { files: ["internal/session/attach_test.go", "internal/session/attach.go"], shared: false }
        : session === "a1b2c3d4e5f60001" ? { files: ["internal/session/session.go", "internal/session/session_test.go", "docs/recovery.md"], shared: true }
          : { files: [], shared: !find(session).worktree },
    ),
  // ?main=stale shows a folder that started while GitHub could not be reached.
  SessionStatus: (session: string) =>
    sideFiles[session] ? later({ repository: true, branch: find(session).branch, main: "main", behind: 0, stale: false, startedMs: Date.now() - 20 * minute, files: sideFiles[session], pending: [], waiting: unplaced }) : later({
      repository: true, branch: "relay/3f9c2a7d41b06e58", main: "main",
      behind: mainView === "stale" ? 0 : 3, stale: mainView === "stale", startedMs: Date.now() - 3 * 86400000,
      files: [
        { path: "internal/desktop/pull_monitor_test.go", kind: "modified", added: 18, removed: 4 },
        { path: "internal/desktop/pull_monitor.go", kind: "modified", added: 6, removed: 2 },
      ],
      pending: clashView && session.startsWith("b7a1") ? ["internal/desktop/pull_monitor.go", "internal/desktop/pull_monitor_test.go"] : [],
    }),
  SessionDiff: (_session: string, _path: string) => later(diff),
};

const versions: Record<string, string> = { Fable: "Fable 5.2", Opus: "Opus 5.5", Haiku: "Haiku 5.5", Astra: "GPT-6.3-Astra", Sol: "GPT-6.2-Sol", Luna: "GPT-6-Luna", Terra: "GPT-6.1 Terra", Neon: "Gemini Neon (High)", Hydrogen: "Gemini Hydrogen (Medium)" };
const chip = (name: string, provider: string, left: number, next = false) => ({ name, provider, version: versions[name] ?? "", next, known: true, left, low: left <= 10 && left > 0, blocked: left <= 0 });
export const Autopilot = {
  Routes: () =>
    later([
      { role: "Plan", hint: "Splits a goal into features and marks the easy ones and the very hard ones.", models: [chip("Fable", "claude", 64, true), chip("Astra", "codex", 78)] },
      { role: "Hard", hint: "Only when the work is very difficult and time consuming.", models: [chip("Fable", "claude", 64, true), chip("Astra", "codex", 78)] },
      { role: "Feature", hint: "One feature goes to one model. The next feature is delegated again, on its own.", models: [chip("Neon", "antigravity", 62, true), chip("Opus", "claude", 64), chip("Sol", "codex", 78)] },
      { role: "Quick", hint: "Only when the goal is defined and the task is easy and simple. Medium thinking, never low.", models: [chip("Haiku", "claude", 64, true), chip("Luna", "codex", 78), chip("Terra", "codex", 78), chip("Hydrogen", "antigravity", 62)] },
      { role: "Review", hint: "Never the model that wrote the change.", models: [chip("Astra", "codex", 78, true), chip("Fable", "claude", 64)] },
      { role: "Security", hint: "Security audit of a change, never by the model that wrote it.", models: [chip("Fable", "claude", 64, true), chip("Astra", "codex", 78), chip("Neon", "antigravity", 62)] },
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
// ?usage=fable for Claude Code's own weekly limit for Fable,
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

const sources: Record<string, string> = { claude: "Session", codex: "App server", antigravity: "CLI" };
const names: Record<string, string> = { claude: "Claude Code", codex: "Codex", antigravity: "Antigravity" };

// row is one limit that can be acted on: a verified percentage read just now.
const row = (provider: string, key: "5h" | "week", fill: number, reset: string, role = "", tone = "", group = ""): Limit => ({
  key, group, label: key === "5h" ? "5-hour" : "Week", title: (group ? group + " · " : "") + (key === "5h" ? "5-hour window" : "Weekly limit"),
  left: fill + "%", verified: true, meter: true, fill, state: fill === 0 ? "Exhausted" : fill <= 5 ? "Prepare handoff" : fill <= 10 ? "Low" : "Available",
  role, tone, reset, note: role === "On hold" ? "on hold" : reset === "Not started" ? "unused" : reset.toLowerCase(), read: "just now", source: sources[provider],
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
    standing("antigravity", "The weekly limit is in charge: no limit has less left.", [row("antigravity", "5h", 100, "Not started", "", "", "Claude and GPT models"), row("antigravity", "week", 100, "Not started", "In charge", "", "Claude and GPT models")], "Claude and GPT models"),
  ],
  fable: [
    standing("claude", "The weekly limit is in charge: it has the least left.", [row("claude", "5h", 96, "4h 28m"), row("claude", "week", 41, "3h 18m", "In charge")]),
    standing("claude", "Blocked by Fable's weekly limit. It resets in 3h 18m.", [row("claude", "5h", 96, "4h 28m", "On hold", "hold"), row("claude", "week", 41, "3h 18m", "On hold", "hold"), row("claude", "week", 0, "3h 18m", "Blocking", "hit", "Fable")], "Fable"),
    codexClear,
    antigravityClear,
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
  Spending: () =>
    later([
      { session: "a1b2c3d4e5f60001", title: "Session recovery", provider: "claude", workspace: "w1", spent: { inputTokens: 1_840_000, outputTokens: 41_000, costUsd: 3.86, turns: 14, tokens: "1.8M in · 41K out", cost: "$3.86" } },
      { session: "a1b2c3d4e5f60007", title: "Regression test", provider: "claude", workspace: "w1", spent: { inputTokens: 612_000, outputTokens: 9_400, costUsd: 1.12, turns: 6, tokens: "612K in · 9.4K out", cost: "$1.12" } },
      { session: "a1b2c3d4e5f60002", title: "Reset timestamps", provider: "codex", workspace: "w1", spent: { inputTokens: 2_300_000, outputTokens: 28_000, costUsd: 0, turns: 11, tokens: "2.3M in · 28K out", cost: "" } },
      { session: "a1b2c3d4e5f60008", title: "Map the CSV columns", provider: "antigravity", workspace: "w2", spent: { inputTokens: 184_000, outputTokens: 3_100, costUsd: 0, turns: 3, tokens: "184K in · 3.1K out", cost: "" } },
    ]),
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

let preferences = {
  autoTitle: false, smartSummary: false, provider: "claude", useEnv: false, githubMode: "gh", githubEnv: false,
  soundMode: "background-or-inactive", soundInput: "macos:Funk", soundDone: "macos:Glass", soundVol: 75, dictation: "claude",
};
// keys says which credentials are saved in Keychain. The preview keeps them in memory.
const keys: Record<string, boolean> = { anthropic: false, openai: true, gemini: false, github: true };
const customSounds: string[] = [];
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
  async PlaySound(_id: string, _volume: number) {},
  async ChooseSound() { return ""; },
  async CustomSounds() { return [...customSounds]; },
  async SetActiveSession(_id: string) {},
};

// Reviews has one page, which no server of its session's serves any more.
export const Reviews = {
  async Open(_session: string, address: string) {
    return address.endsWith("/reattach-plan.html") ? { address, title: "Reattach plan", html: page } : { address: "", title: "", html: "" };
  },
  async Submit(_session: string, _page: string, _target: string, _kind: string, _body: string) {
    return { delivered: false, status: 0, type: "", body: "" };
  },
  async Browser(_session: string, _address: string) {},
};

// Voice says one sentence, as loud as a person says it. ?voice=apple has Apple listen.
const spoken = "Ask Codex to rebase the worktree, then run the linter and fix the hook in Composer.tsx. Also check the token regex.";
let dictation = 0;
let speaking = 0;
let heardSoFar = "";
export const Voice = {
  async Available() { return true; },
  async Start(_locale: string, _workspace: string, _session: string) {
    clearInterval(speaking);
    const session = ++dictation;
    const apple = new URLSearchParams(location.search).get("voice") === "apple";
    const who = apple ? { by: "apple", note: "Claude Code's voice needs a claude.ai sign-in." } : { by: "claude" };
    const words = spoken.split(" ");
    let beat = 0;
    heardSoFar = "";
    speaking = window.setInterval(() => {
      if (beat++ < 8) return;
      const at = beat - 8;
      heardSoFar = words.slice(0, Math.floor(at / 6)).join(" ");
      const level = at > words.length * 6 ? 0 : Math.round(4 + 4 * Math.sin(at * 1.9) * Math.sin(at * 0.43));
      void Events.Emit(RelayVoiceUpdated, { session, listening: true, interim: heardSoFar, level, ...who });
    }, 50);
    return session;
  },
  async Stop() {
    clearInterval(speaking);
    const session = dictation;
    window.setTimeout(() => void Events.Emit(RelayVoiceUpdated, { session, listening: false, final: heardSoFar }), 500);
  },
};

export { Appearance } from "./appearance";
