// What the window knows and what it remembers about how the person left it.
//
// Sessions and workspaces come from Go and are never invented here. The
// layout (theme, wallpaper, open panels, the session picked in each workspace) is kept
// in this browser's storage so the window reopens as it was closed.
import { useEffect, useSyncExternalStore } from "react";
import { Browser, Events } from "@wailsio/runtime";
import { RelayChatEnded, RelayChatUpdated, RelayCompareProgress, RelayComparisonsChanged, RelayInboxChanged, RelayProvidersChanged, RelayPullChanged, RelaySessionChanged, RelayUsageChanged } from "../bindings/events";
import { Appearance, Autopilot, Chats, Handoffs, Providers, Repositories, Reviews, Sessions, Settings, Tasks, Usage, Workspaces } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Draft } from "../bindings/github.com/AMohamed0/relay/internal/chat";
import { arrive, caughtUp, watch } from "./away";
import { Conversation } from "./conversation";
import { needsYou, stateOf } from "./status";
import type { Allowance, Comparison, CompareSide, InboxItem, IncidentItem, Proposal, Provider, Recap, Repository, Session, Task, Workspace } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Kind } from "../bindings/github.com/AMohamed0/relay/internal/wallpaper";
import { plainLook, rememberedLook } from "./look";
import type { Look } from "./look";

export type { Allowance, InboxItem, IncidentItem, Proposal, Provider, Repository, Session, Task, Workspace };

// Update is what Go answers when asked whether a newer Relay exists.
export type Update = Awaited<ReturnType<typeof Settings.CheckUpdate>>;

export type Unsent = { draft: Pick<Draft, "text" | "attachments">; problem: string };

// StartingSession holds the optimistic session header and opening prompt shown
// immediately while Sessions.Start creates the worktree and launches the host.
export type StartingSession = {
  workspace: string;
  provider: string;
  title: string;
  prompt: string;
};

// Away is a break the person came back from.
export type Away = {
  // sinceMs is when they left.
  sinceMs: number;
  // sessions are the ones something happened in before they were back, by ID.
  sessions: string[];
  // seen means Home has shown it.
  seen: boolean;
};

// Review is a page a session made for the person. made counts the versions of it that were opened.
export type Review = { address: string; title: string; html: string; shown: boolean; made: number };

type Place = { active: string | null; split: boolean; peer?: string | null };

type Layout = Look & {
  rail: boolean;
  inspector: boolean;
  // focus gives the window to one conversation, with the sidebar and the inspector as an icon strip
  // and a line. Both keep their own setting for when it ends.
  focus: boolean;
  // changes shows the inspector's list of changed files.
  changes: boolean;
  // still pauses the status animations for people who asked for that here.
  still: boolean;
  workspace: string | null;
  // closed lists the workspace groups the person folded away.
  closed: string[];
  places: Record<string, Place>;
  provider: string;
  modes: Record<string, string>;
};

export type State = Layout & {
  // screen is what the middle of the window shows: the selected workspace,
  // or one of the pages listed in pages.tsx, by its ID.
  screen: string;
  // panel shows the inspector in the Focus view, where it starts as a line.
  panel: boolean;
  loaded: boolean;
  // problem is why the window cannot show anything real, in plain words.
  problem: string;
  workspaces: Workspace[];
  sessions: Session[];
  providers: Provider[];
  // repos holds what Git says about each workspace folder, by workspace ID.
  repos: Record<string, Repository>;
  // folders holds what Git says about each session's own worktree, by session ID,
  // compared with the commit the worktree started from. Null means it could not be read.
  folders: Record<string, Repository | null>;
  // settled lists the clashes between two sessions' files that the person dealt with (Clash.tsx).
  settled: string[];
  // vscode says whether VS Code is installed, so folders and files can be opened in it.
  vscode: boolean;
  // inbox holds every report from a delegation, newest first.
  inbox: InboxItem[];
  // incidents holds deduplicated recovery and PR alerts, newest first.
  incidents: IncidentItem[];
  // proposals are delegations a session asked for that wait for a yes.
  proposals: Proposal[];
  // reports counts the times Go said the inbox or a task changed. A page that reads something Go
  // keeps beside the inbox, such as Autopilot's log, reads it again when this moves.
  reports: number;
  // usage is each provider's allowance as Go last worded it, one entry for each model group.
  usage: Allowance[];
  // comparisons are the tasks given to two models that the person has not settled, newest first.
  comparisons: Comparison[];
  // comparing says what a comparison that is being started waits for.
  comparing: string;
  // recaps are what each session said last, by session ID, as Go keeps it.
  recaps: Record<string, Recap>;
  // away is the last break the person came back from, until they clear it.
  away: Away | null;
  // unsent holds each first message that could not be sent, and why, by session ID, until the
  // session's message box takes it.
  unsent: Record<string, Unsent>;
  // reviews holds the page each session opened last, by session ID, for as long as the window is open.
  reviews: Record<string, Review>;
  // update is the last check for a newer Relay, or why it could not be made.
  update: { checking: boolean; result: Update | null; problem: string };
  // starting is an in-flight single session launch so the UI transitions on frame 0.
  starting: StartingSession | null;
  // startProblem carries an error from a failed optimistic start back to Blank.
  startProblem: { workspace: string; text: string } | null;
};

const key = "relay.layout.v1";

const defaults: Layout = {
  ...plainLook,
  rail: true,
  inspector: true,
  focus: false,
  changes: false,
  still: false,
  workspace: null,
  closed: [],
  places: {},
  provider: "claude",
  modes: {},
};

function remembered(): Layout {
  try {
    const raw = JSON.parse(localStorage.getItem(key) ?? "{}");
    if (!raw || typeof raw !== "object" || Array.isArray(raw)) return defaults;
    const saved = raw as Partial<Layout>;
    return {
      ...rememberedLook(saved),
      rail: typeof saved.rail === "boolean" ? saved.rail : defaults.rail,
      inspector: typeof saved.inspector === "boolean" ? saved.inspector : defaults.inspector,
      focus: typeof saved.focus === "boolean" ? saved.focus : defaults.focus,
      changes: typeof saved.changes === "boolean" ? saved.changes : defaults.changes,
      still: typeof saved.still === "boolean" ? saved.still : defaults.still,
      workspace: typeof saved.workspace === "string" || saved.workspace === null ? saved.workspace : defaults.workspace,
      closed: Array.isArray(saved.closed) ? saved.closed.filter((id): id is string => typeof id === "string") : defaults.closed,
      places: saved.places && typeof saved.places === "object" && !Array.isArray(saved.places) ? saved.places : defaults.places,
      provider: typeof saved.provider === "string" ? saved.provider : defaults.provider,
      modes: saved.modes && typeof saved.modes === "object" && !Array.isArray(saved.modes) ? saved.modes : defaults.modes,
    };
  } catch {
    return defaults;
  }
}

let state: State = { ...remembered(), screen: "workspace", panel: false, loaded: false, problem: "", workspaces: [], sessions: [], providers: [], repos: {}, folders: {}, settled: [], vscode: false, inbox: [], incidents: [], proposals: [], reports: 0, usage: [], comparisons: [], comparing: "", recaps: {}, away: null, unsent: {}, reviews: {}, update: { checking: false, result: null, problem: "" }, starting: null, startProblem: null };
let reportedActive = "";
const listeners = new Set<() => void>();

const layoutKeys: (keyof Layout)[] = ["theme", "themes", "wallpaper", "own", "show", "cards", "rail", "inspector", "focus", "changes", "still", "workspace", "closed", "places", "provider", "modes"];

function equalGoal(a: Session["goal"], b: Session["goal"]): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return a.goal === b.goal && a.state === b.state && a.checker === b.checker && a.model === b.model && a.report === b.report && a.told === b.told;
}

function sameSession(a: Session, b: Session): boolean {
  return (
    a.id === b.id &&
    a.workspace === b.workspace &&
    a.provider === b.provider &&
    a.title === b.title &&
    a.model === b.model &&
    a.group === b.group &&
    a.effort === b.effort &&
    a.mode === b.mode &&
    a.createdMs === b.createdMs &&
    a.ended === b.ended &&
    a.terminal === b.terminal &&
    a.live === b.live &&
    a.legacy === b.legacy &&
    a.status === b.status &&
    a.kind === b.kind &&
    a.message === b.message &&
    a.background === b.background &&
    a.asks === b.asks &&
    a.reason === b.reason &&
    a.exitCode === b.exitCode &&
    a.signal === b.signal &&
    a.changedMs === b.changedMs &&
    a.usedMs === b.usedMs &&
    a.resumable === b.resumable &&
    a.parked === b.parked &&
    a.parent === b.parent &&
    a.task === b.task &&
    a.worktree === b.worktree &&
    a.branch === b.branch &&
    a.copied === b.copied &&
    a.version === b.version &&
    a.update === b.update &&
    a.pinnedMs === b.pinnedMs &&
    a.archived === b.archived &&
    a.spent.inputTokens === b.spent.inputTokens &&
    a.spent.outputTokens === b.spent.outputTokens &&
    a.spent.costUsd === b.spent.costUsd &&
    a.spent.turns === b.spent.turns &&
    a.spent.tokens === b.spent.tokens &&
    a.spent.cost === b.spent.cost &&
    equalGoal(a.goal, b.goal)
  );
}

function set(change: Partial<State>) {
  const prev = state;
  state = { ...state, ...change };
  // Only serialize and write layout preferences when a Layout key actually changed.
  let layoutChanged = false;
  for (const k of layoutKeys) {
    if (k in change && prev[k] !== state[k]) {
      layoutChanged = true;
      break;
    }
  }
  if (layoutChanged) {
    const { theme, themes, wallpaper, own, show, cards, rail, inspector, focus, changes, still, workspace, closed, places, provider, modes } = state;
    try {
      localStorage.setItem(key, JSON.stringify({ theme, themes, wallpaper, own, show, cards, rail, inspector, focus, changes, still, workspace, closed, places, provider, modes }));
    } catch {
      // Storage failures must never stop the window from updating.
    }
  }
  const active = state.screen === "workspace" ? (activeSession(state)?.id ?? "") : "";
  if (active !== reportedActive) {
    reportedActive = active;
    void Settings.SetActiveSession(active).catch(() => undefined);
  }
  for (const listener of listeners) listener();
}

// onScreen counts the panes showing each session. Relay moves a session to a
// newer provider program only once it has been off screen for a while, so one
// the person is using never restarts under them. A hidden window shows none.
const onScreen = new Map<string, number>();

function tellShowing() {
  void Sessions.Showing(document.hidden ? [] : [...onScreen.keys()]).catch(() => undefined);
}

export function useOnScreen(id: string) {
  useEffect(() => {
    onScreen.set(id, (onScreen.get(id) ?? 0) + 1);
    tellShowing();
    return () => {
      const left = (onScreen.get(id) ?? 1) - 1;
      if (left > 0) onScreen.set(id, left);
      else onScreen.delete(id);
      tellShowing();
    };
  }, [id]);
}

export function useRelay(): State {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => state,
  );
}

// isPage reports whether an address may be a page a session made: one served on this Mac, or an
// .html file. Go decides whether it is this session's.
export function isPage(address: string): boolean {
  if (/^http:\/\/(localhost|127\.0\.0\.1|\[::1\]):\d+(?![^/?#])/i.test(address)) return true;
  return /^(file:\/\/|(?![a-z][a-z0-9+.-]*:|\/\/))[^?#]+\.html?$/i.test(address);
}

// message turns whatever a call rejected with into a line for the person.
export function message(error: unknown): string {
  const text = error instanceof Error ? error.message : String(error);
  return text.replace(/^(Error: )+/, "");
}

// byRecent orders sessions by when the person last used them, then newest
// created, then ID. What a session does by itself never moves it.
export function byRecent(a: Session, b: Session): number {
  return b.usedMs - a.usedMs || b.createdMs - a.createdMs || a.id.localeCompare(b.id);
}

const workspaceSessionsCache = new WeakMap<Session[], Map<string, Session[]>>();
const emptySessions: Session[] = [];

// Open sessions are the ones the person has not ended, most recently used first.
// Cached per sessions array snapshot so repeated Sidebar/Toolbar/Workspace lookups are O(1).
export function sessionsIn(s: State, workspace: string): Session[] {
  let byWorkspace = workspaceSessionsCache.get(s.sessions);
  if (!byWorkspace) {
    byWorkspace = new Map();
    for (const one of s.sessions) {
      if (one.ended) continue;
      let list = byWorkspace.get(one.workspace);
      if (!list) byWorkspace.set(one.workspace, (list = []));
      list.push(one);
    }
    for (const list of byWorkspace.values()) list.sort(byRecent);
    workspaceSessionsCache.set(s.sessions, byWorkspace);
  }
  return byWorkspace.get(workspace) ?? emptySessions;
}

export function placeOf(s: State, workspace: string | null): Place {
  return (workspace && s.places[workspace]) || { active: null, split: false };
}

// The session on screen: the one picked in this workspace, if it is still open.
export function activeSession(s: State): Session | null {
  if (!s.workspace) return null;
  const open = sessionsIn(s, s.workspace);
  return open.find((one) => one.id === placeOf(s, s.workspace).active) ?? null;
}

function place(workspace: string, change: Partial<Place>) {
  set({ places: { ...state.places, [workspace]: { ...placeOf(state, workspace), ...change } } });
}

// arrival remembers where the person is before something slow, such as a session that takes a
// while to start, and returns what shows a session once it is there. Someone who has gone
// elsewhere meanwhile is left where they are, so what they type stays where they type it.
function arrival(): (session: Session) => boolean {
  const here = () => JSON.stringify([state.screen, state.workspace, placeOf(state, state.workspace).active]);
  const from = here();
  return (session) => {
    if (here() !== from) return false;
    actions.pick(session);
    return true;
  };
}

function merge(changed: Session) {
  const before = state.sessions.find((one) => one.id === changed.id);
  if (before && sameSession(before, changed)) return;
  set({ sessions: before ? state.sessions.map((one) => (one.id === changed.id ? changed : one)) : [...state.sessions, changed] });
  // A turn that ends, or a program that stops, may have changed files.
  const wasBusy = !before || before.status === "working" || before.live !== changed.live;
  if (wasBusy && changed.status !== "working") {
    if (changed.worktree) void refreshFolder(changed.id);
    else void refreshRepo(changed.workspace);
  }
  if (changed.status !== "working") recapSoon();
}

async function readRecaps(): Promise<Record<string, Recap>> {
  const recaps = (await Sessions.Recaps()) ?? [];
  return Object.fromEntries(recaps.map((one) => [one.session, one]));
}

// recapSoon reads what the sessions said last again, once for changes that come together.
let recapTimer = 0;
function recapSoon() {
  clearTimeout(recapTimer);
  recapTimer = window.setTimeout(() => {
    void readRecaps().then(
      (recaps) => set({ recaps }),
      () => undefined,
    );
  }, 250);
}

// returned notes which sessions something happened in since the person left. What they do after
// that is not news to them, so the list does not grow.
function returned(sinceMs: number) {
  const sessions = state.sessions.filter((one) => !one.ended && !one.archived && one.changedMs > sinceMs).map((one) => one.id);
  if (sessions.length === 0) {
    caughtUp();
    return;
  }
  set({ away: { sinceMs, sessions, seen: false } });
}

// refreshFolder asks Git about one session's own worktree again.
async function refreshFolder(session: string) {
  try {
    const folder = await Repositories.SessionStatus(session);
    set({ folders: { ...state.folders, [session]: folder } });
  } catch {
    set({ folders: { ...state.folders, [session]: null } });
  }
}

// freshen fetches origin's main branch for a workspace, then asks again how
// far each session's own folder is behind it. A workspace fetched within the
// last minute is not fetched again, and one without origin is left as it is.
async function freshen(workspace: string) {
  try {
    await Repositories.Freshen(workspace);
  } catch {
    // Offline or signed out: the counts stay as Git last fetched them.
  }
  for (const one of state.sessions) {
    if (one.workspace === workspace && one.worktree && !one.ended) void refreshFolder(one.id);
  }
}

// lookForVSCode checks again whether VS Code is installed.
async function lookForVSCode() {
  const vscode = await Workspaces.HasVSCode().catch(() => false);
  if (vscode !== state.vscode) set({ vscode });
}

// refreshRepo asks Git about one workspace again. A folder that is not a
// repository, or a Mac without Git, simply shows no branch and no changes.
async function refreshRepo(workspace: string) {
  try {
    const repo = await Repositories.Status(workspace);
    set({ repos: { ...state.repos, [workspace]: repo } });
  } catch {
    const { [workspace]: _gone, ...rest } = state.repos;
    set({ repos: rest });
  }
}

// refreshInbox reads the inbox again. Go says when: after every report, and
// after anything this window or the relay command does to a task.
async function refreshInbox() {
  try {
    const [inbox, incidents, proposals] = await Promise.all([Tasks.Inbox(), Tasks.Incidents(), Tasks.Proposals()]);
    set({ inbox, incidents, proposals });
  } catch {
    // The inbox on screen stays until the next change brings a fresh one.
  }
}

let following = false;
let launched = false;

// load asks Go for everything once, then follows each session as it changes.
export async function load() {
  if (!following) {
    following = true;
    Events.On(RelaySessionChanged, (event) => merge(event.data));
    Events.On(RelayInboxChanged, () => {
      set({ reports: state.reports + 1 });
      void refreshInbox();
    });
    Events.On(RelayUsageChanged, (event) => set({ usage: event.data }));
    // A provider's tool said anew which models it offers.
    Events.On(RelayProvidersChanged, (event) => set({ providers: event.data }));
    Events.On(RelayCompareProgress, (event) => set({ comparing: event.data }));
    Events.On(RelayComparisonsChanged, (event) => set({ comparisons: event.data ?? [] }));
    // Files may have changed while the person was in another app.
    // Main may also have moved on, so each session's folder says again how far behind it is.
    document.addEventListener("visibilitychange", tellShowing);
    let lastFocusRefresh = 0;
    window.addEventListener("focus", () => {
      if (!state.workspace) return;
      const now = Date.now();
      if (now - lastFocusRefresh < 5000) return;
      lastFocusRefresh = now;
      void refreshRepo(state.workspace);
      void freshen(state.workspace);
      void lookForVSCode();
      // A provider's program may have been updated meanwhile.
      void Providers.CheckTools().catch(() => undefined);
    });
    // A merged pull request moves main on.
    Events.On(RelayPullChanged, (event) => {
      const update = event.data;
      if (update?.state?.pull?.state === "MERGED") void freshen(update.workspace);
      if (update?.state?.pull?.state === "OPEN") {
        for (const one of state.sessions) {
          if (one.workspace === update.workspace && one.worktree && !one.ended && state.folders[one.id]?.behind) void refreshFolder(one.id);
        }
      }
    });
    // The Check for Updates command comes from the menu. Its answer is kept in the store, where Settings and About both read it.
    window.addEventListener("relay:check-updates", () => void actions.checkUpdates());
  }
  try {
    const [workspaces, sessions, providers, inbox, incidents, proposals, recaps] = await Promise.all([Workspaces.List(), Sessions.List(), Providers.List(), Tasks.Inbox(), Tasks.Incidents(), Tasks.Proposals(), readRecaps().catch(() => ({}))]);
    const workspace = workspaces.some((w) => w.id === state.workspace) ? state.workspace : (workspaces[0]?.id ?? null);
    const provider = providers.find((p) => p.id === state.provider && p.installed) ?? providers.find((p) => p.installed);
    set({ workspaces, sessions, providers, inbox, incidents, proposals, recaps, workspace, provider: provider?.id ?? state.provider, loaded: true, problem: "" });
    if (!launched) {
      launched = true;
      const since = arrive(true);
      if (since) returned(since);
      // Relay opens on what happened while it was closed, and where it was left when nothing did.
      if (news(state).length > 0) set({ screen: "home" });
      watch(returned);
    }
    for (const one of workspaces) void refreshRepo(one.id);
    if (workspace) void freshen(workspace);
    void lookForVSCode();
    void Sessions.Comparisons().then(
      (comparisons) => set({ comparisons: comparisons ?? [] }),
      () => undefined,
    );
    // Limits are an extra: the window opens without them, and shows them once they are read.
    void Usage.List().then(
      (usage) => set({ usage }),
      () => undefined,
    );
  } catch (error) {
    set({ loaded: true, problem: message(error) });
  }
}

// A first slash command belongs to the window, never to the terminal paste
// path for ordinary prompts. The session's message box claims it once, after
// the host advertises it. check means another model checks the goal it sets.
export type FirstCommand = { name: string; args: string; check?: boolean };
export const firstCommands = new Map<string, FirstCommand>();
// openingPrompts hands a newly started session's opening message directly to
// its Pane's Conversation so the user bubble stays visible without a blank gap.
export const openingPrompts = new Map<string, { text: string; hasAttachments: boolean }>();

// begin sends a new session's first message, one with attachments or a long text, as soon as its
// provider is at rest, whatever is on screen by then. A message that could not be sent goes to the
// session's message box, with the reason.
async function begin(session: string, draft: Draft) {
  const conversation = new Conversation();
  let view = "";
  // The first events of a view can come before Go has said its ID.
  let early: { view: string; take: () => void }[] = [];
  const hear = (from: string, take: () => void) => {
    if (!view) early.push({ view: from, take });
    else if (from === view) take();
  };
  let stop = () => {};
  try {
    await new Promise<void>((ready, fail) => {
      const offUpdate = Events.On(RelayChatUpdated, (event) => hear(event.data.view, () => conversation.apply(event.data.updates ?? [])));
      const offEnd = Events.On(RelayChatEnded, (event) => hear(event.data, () => fail(new Error("The session stopped before this message was sent."))));
      stop = () => {
        offUpdate();
        offEnd();
      };
      conversation.onChange(() => {
        if (["idle", "done"].includes(conversation.state().status)) ready();
      });
      Chats.Open(session).then((id) => {
        view = id;
        for (const one of early) if (one.view === id) one.take();
        early = [];
      }, fail);
    });
    await Chats.SendDraft(view, draft);
  } catch (error) {
    set({ unsent: { ...state.unsent, [session]: { draft, problem: message(error) } } });
  } finally {
    stop();
    if (view) void Chats.Close(view);
  }
}

// news lists the sessions with something to tell since the person left: the ones that wait for them
// first, the longest wait leading, then those that ended badly, then the rest, the latest first.
export function news(s: State): Session[] {
  if (!s.away) return [];
  const { sinceMs, sessions } = s.away;
  const rank = (one: Session) => (needsYou(one) ? 0 : ["lost", "failed"].includes(stateOf(one)) ? 1 : 2);
  return s.sessions
    .filter((one) => sessions.includes(one.id) && !one.ended && !one.archived)
    .filter((one) => (s.recaps[one.id]?.saidMs ?? 0) > sinceMs || !["idle", "starting"].includes(stateOf(one)))
    .sort((a, b) => rank(a) - rank(b) || (needsYou(a) ? a.changedMs - b.changedMs : b.changedMs - a.changedMs));
}

export const actions = {
  reload: load,
  refreshRepo,
  // isRepository waits for Git to say whether a workspace is in a repository. Where Git cannot say,
  // it cannot make a folder for a session either.
  async isRepository(workspace: string): Promise<boolean> {
    await refreshRepo(workspace);
    return state.repos[workspace]?.repository ?? false;
  },
  refreshFolder,
  freshen,
  // settle takes a clash between two sessions' files off both of them, until another file joins it.
  settle(clash: string) {
    if (!state.settled.includes(clash)) set({ settled: [...state.settled, clash] });
  },
  // show switches the middle of the window to a page, or back to the workspace.
  show(screen: string) {
    set({ screen });
  },
  // sawNews says that Home has shown what happened while the person was away, and clearNews takes it off Home.
  sawNews() {
    caughtUp();
    if (state.away && !state.away.seen) set({ away: { ...state.away, seen: true } });
  },
  clearNews() {
    caughtUp();
    set({ away: null });
  },
  // newSession shows the New session form of the selected workspace.
  newSession() {
    set({ screen: "workspace" });
    if (state.workspace) place(state.workspace, { active: null, split: false });
  },
  // look changes the theme or the wallpaper.
  look(change: Partial<Look>) {
    set(change);
  },
  // wallpaper has the window put the wallpaper behind the page. A file that is gone gives way to Ridges.
  async wallpaper(day: boolean) {
    const { wallpaper, own, still } = state;
    const yours = wallpaper === "own" ? own : null;
    try {
      await Appearance.ShowWallpaper({ kind: (yours?.kind ?? wallpaper) as Kind, file: yours?.file ?? "", day, still });
    } catch {
      if (yours && state.own === yours) set({ wallpaper: "ridges", own: null });
    }
  },
  rail(open?: boolean) {
    set({ rail: typeof open === "boolean" ? open : !state.rail });
  },
  // changes opens or folds the inspector's list of changed files, in every session.
  changes() {
    set({ changes: !state.changes });
  },
  // inspector shows or hides the inspector. Without a say it switches.
  // In split view the inspector is hidden, so toggling it exits split view and shows it.
  inspector(open?: boolean) {
    const splitOpen = state.workspace != null && placeOf(state, state.workspace).split && sessionsIn(state, state.workspace).length > 1;
    const page = activeSession(state)?.id;
    // The inspector and a page take turns beside the conversation.
    if (page && state.reviews[page]?.shown && open !== false) {
      actions.page(page, false);
      open = true;
    }
    if (splitOpen && open !== false) {
      place(state.workspace!, { split: false });
      set(state.focus ? { panel: true } : { inspector: true });
      return;
    }
    if (state.focus) set({ panel: typeof open === "boolean" ? open : !state.panel });
    else set({ inspector: typeof open === "boolean" ? open : !state.inspector });
  },
  // openAddress opens what a session's conversation or its page links to: a page the session made
  // beside the conversation, and anything else in the person's browser.
  async openAddress(session: string, address: string) {
    if (!isPage(address)) {
      if (/^https?:/i.test(address)) await Browser.OpenURL(address);
      return;
    }
    const page = await Reviews.Open(session, address);
    const before = state.reviews[session];
    if (page.address) {
      const same = before?.address === page.address && before.html === page.html;
      set({ reviews: { ...state.reviews, [session]: { ...page, shown: true, made: same ? before.made : (before?.made ?? 0) + 1 } } });
    } else if (before?.address !== address) {
      await Browser.OpenURL(address);
      return;
    }
    // A page whose server has gone since is still here.
    actions.page(session, true);
  },
  // page shows or hides the page a session made.
  page(session: string, shown: boolean) {
    const review = state.reviews[session];
    if (!review) return;
    set({ reviews: { ...state.reviews, [session]: { ...review, shown } } });
    const workspace = state.sessions.find((one) => one.id === session)?.workspace;
    if (shown && workspace) place(workspace, { split: false });
  },
  // focus enters or leaves the Focus view.
  focus() {
    set({ focus: !state.focus, panel: false });
  },
  still(on: boolean) {
    set({ still: on });
  },
  fold(workspace: string) {
    const closed = state.closed.includes(workspace) ? state.closed.filter((id) => id !== workspace) : [...state.closed, workspace];
    set({ closed });
  },
  // openWorkspace shows a workspace's New session form.
  openWorkspace(workspace: string) {
    set({ screen: "workspace", workspace, closed: state.closed.filter((id) => id !== workspace) });
    place(workspace, { active: null, split: false });
    void freshen(workspace);
  },
  pick(session: Session) {
    const moved = session.workspace !== state.workspace;
    set({ screen: "workspace", workspace: session.workspace, closed: state.closed.filter((id) => id !== session.workspace) });
    place(session.workspace, { active: session.id, peer: null });
    if (moved) void freshen(session.workspace);
  },
  openSplit(session: Session) {
    const current = activeSession(state);
    const other = current && current.workspace === session.workspace && current.id !== session.id ? current.id : null;
    set({ screen: "workspace", workspace: session.workspace, closed: state.closed.filter((id) => id !== session.workspace) });
    place(session.workspace, { active: session.id, split: true, peer: other });
  },
  split() {
    if (state.workspace) {
      const next = !placeOf(state, state.workspace).split;
      place(state.workspace, { split: next, peer: next ? placeOf(state, state.workspace).peer : null });
    }
  },
  provider(id: string) {
    set({ provider: id });
  },
  // autopilot turns Autopilot on or off for a workspace.
  // setSetup saves the command run once in each new session folder of a workspace.
  async setSetup(workspace: string, command: string) {
    const changed = await Workspaces.SetSetup(workspace, command);
    set({ workspaces: state.workspaces.map((one) => (one.id === changed.id ? changed : one)) });
  },
  async autopilot(workspace: string, on: boolean) {
    const changed = await Autopilot.Set(workspace, on);
    set({ workspaces: state.workspaces.map((one) => (one.id === changed.id ? changed : one)) });
  },
  // disconnectAntigravity removes the entry an earlier Relay left in the person's Antigravity hooks file and leaves the others.
  async disconnectAntigravity() {
    set({ providers: await Providers.DisconnectAntigravity() });
  },
  // checkUpdates asks Go whether a newer Relay exists. Settings and About show the answer.
  async checkUpdates() {
    if (state.update.checking) return;
    set({ update: { checking: true, result: null, problem: "" } });
    try {
      set({ update: { checking: false, result: await Settings.CheckUpdate(), problem: "" } });
    } catch (error) {
      set({ update: { checking: false, result: null, problem: message(error) } });
    }
  },
  mode(provider: string, mode: string) {
    set({ modes: { ...state.modes, [provider]: mode } });
  },
  async addWorkspace(request: { folder: string; create: boolean; name: string }) {
    const made = await Workspaces.Add(request);
    set({ workspaces: [...state.workspaces, made] });
    actions.openWorkspace(made.id);
    void refreshRepo(made.id);
  },
  // trustWorkspace records that the person trusts a workspace's folder, which sessions there need.
  async trustWorkspace(workspace: string) {
    const changed = await Workspaces.Trust(workspace);
    set({ workspaces: state.workspaces.map((one) => (one.id === changed.id ? changed : one)) });
  },
  // removeWorkspace takes a workspace out of Relay. Its folder stays.
  async removeWorkspace(workspace: string) {
    await Workspaces.Remove(workspace);
    const workspaces = state.workspaces.filter((one) => one.id !== workspace);
    const next = state.workspace === workspace ? (workspaces[0]?.id ?? null) : state.workspace;
    set({ workspaces, workspace: next, closed: state.closed.filter((id) => id !== workspace) });
  },
  // An empty model or effort means the provider's default.
  // A conversation is one the person had with the provider before, which the session carries on.
  async start(request: { workspace: string; provider: string; mode: string; model: string; effort: string; prompt: string; conversation?: string; title?: string; ownFolder?: boolean }, command?: FirstCommand, draft?: Draft) {
    const prompt = request.prompt.trim();
    const named = (request.title ?? prompt).trim();
    const title = named.length > 48 ? named.slice(0, 47).trimEnd() + "…" : named;
    const arrive = arrival();
    const optimistic = !command && !request.conversation && prompt !== "";
    const pendingStart: StartingSession | null = optimistic ? { workspace: request.workspace, provider: request.provider, title, prompt: draft?.text?.trim() || prompt } : null;
    if (pendingStart) set({ starting: pendingStart, startProblem: null });
    else if (state.startProblem?.workspace === request.workspace) set({ startProblem: null });
    try {
      const started = await Sessions.Start({ ...request, conversation: request.conversation ?? "", ownFolder: request.ownFolder ?? false, prompt: command || draft ? "" : prompt, title });
      if (command) firstCommands.set(started.id, command);
      if (pendingStart) openingPrompts.set(started.id, { text: pendingStart.prompt, hasAttachments: !!draft?.attachments?.length });
      if (state.starting === pendingStart) set({ starting: null });
      merge(started);
      if (draft) void begin(started.id, draft);
      arrive(started);
    } catch (error) {
      if (state.starting === pendingStart) set({ starting: null, startProblem: { workspace: request.workspace, text: message(error) } });
      throw error;
    }
  },
  takeStartProblem(workspace: string): string {
    if (state.startProblem?.workspace !== workspace) return "";
    const text = state.startProblem.text;
    set({ startProblem: null });
    return text;
  },
  // dropGoalCheck asks for no check of a session's goal after all, or takes its outcome off the screen.
  async dropGoalCheck(session: string) {
    merge(await Sessions.DropGoalCheck(session));
  },
  // compare gives one task to two models, each in a folder of its own, and shows both side by side.
  async compare(request: { workspace: string; provider: string; mode: string; model: string; effort: string; prompt: string }, other: CompareSide) {
    const prompt = request.prompt.trim();
    const title = prompt.length > 40 ? prompt.slice(0, 39).trimEnd() + "…" : prompt;
    const arrive = arrival();
    set({ comparing: "" });
    const made = await Sessions.Compare({ ...request, prompt, title, conversation: "", ownFolder: true, other });
    if (!made) return;
    merge(made.first);
    merge(made.second);
    set({ comparisons: [made.comparison, ...state.comparisons.filter((one) => one.id !== made.comparison.id)] });
    if (arrive(made.first)) place(made.first.workspace, { split: true });
  },
  // keep settles a comparison on one of its two sessions. The other and the reviewer end.
  async keep(comparison: string, session: string) {
    const arrive = arrival();
    await Sessions.Keep(comparison, session);
    set({ comparisons: state.comparisons.filter((one) => one.id !== comparison) });
    const kept = state.sessions.find((one) => one.id === session);
    if (kept && arrive(kept)) place(kept.workspace, { split: false });
  },
  // startReview has a model the person picked compare the two sides. Nothing else starts one.
  async startReview(comparison: string, provider: string, model: string) {
    await Sessions.StartReview(comparison, provider, model);
  },
  async skipReview(comparison: string, skipped: boolean) {
    await Sessions.SkipReview(comparison, skipped);
  },
  // putChanges puts what a session did in its private copy into the project.
  async putChanges(session: string) {
    try {
      await Sessions.PutChanges(session);
    } finally {
      void actions.refreshFolder(session);
    }
  },
  // takeUnsent hands over, once, a session's first message that could not be sent.
  takeUnsent(id: string): Unsent | undefined {
    const { [id]: taken, ...rest } = state.unsent;
    if (taken) set({ unsent: rest });
    return taken;
  },
  async resume(id: string) {
    merge(await Sessions.Resume(id));
  },
  // fork starts a session on a copy of another session's conversation, and shows it.
  async fork(id: string) {
    const arrive = arrival();
    const copy = await Sessions.Fork(id);
    merge(copy);
    arrive(copy);
  },
  async recoverLegacy(session: Session) {
    merge(await Sessions.RecoverLegacy(session.id, session.terminal));
  },
  async restart(id: string) {
    merge(await Sessions.Restart(id));
  },
  async end(id: string) {
    const ended = await Sessions.End(id);
    merge(ended);
    const remaining = sessionsIn(state, ended.workspace);
    // The window moves on to the most recently used open session, if the workspace has one.
    const cur = placeOf(state, ended.workspace);
    if (cur.active === id) {
      place(ended.workspace, { active: remaining[0]?.id ?? null, split: false, peer: null });
    } else if (remaining.length < 2 && cur.split) {
      place(ended.workspace, { split: false, peer: null });
    } else if (cur.peer === id) {
      place(ended.workspace, { peer: null });
    }
  },
  async rename(id: string, title: string) {
    merge(await Sessions.Rename(id, title));
  },
  // pin keeps a session at the top of its workspace's list, or lets it go back to its place.
  async pin(id: string, pinned: boolean) {
    merge(await Sessions.Pin(id, pinned));
  },
  // archive folds a session that isn't running away at the end of its workspace's list, or brings it back.
  async archive(id: string, archived: boolean) {
    merge(await Sessions.Archive(id, archived));
  },
  // delegate hands a task to a new session and shows that session.
  async delegate(request: { session: string; provider: string; task: string; writes: boolean; model: string; effort: string }) {
    const arrive = arrival();
    const worker = await Tasks.Delegate({ ...request, mode: "" });
    merge(worker);
    arrive(worker);
  },
  // retry starts a new worker on a task. The inbox stays on screen.
  async retry(task: string) {
    merge(await Tasks.Retry(task));
  },
  async markRead(id: number) {
    await Tasks.MarkRead(id);
  },
  async markAllRead() {
    await Tasks.MarkAllRead();
  },
  // clearRead takes read reports and alerts that wait for nothing more off the Inbox list.
  async clearRead() {
    await Tasks.ClearRead();
  },
  // approveHandoff carries out a handoff or a return the person has read, and shows the receiver.
  async approveHandoff(id: string) {
    const arrive = arrival();
    const receiver = await Handoffs.Approve(id);
    merge(receiver);
    arrive(receiver);
  },
  // approve says yes to a delegation a session asked for, and shows its worker.
  async approve(id: number) {
    const arrive = arrival();
    const worker = await Tasks.Approve(id);
    merge(worker);
    arrive(worker);
  },
  async decline(id: number) {
    await Tasks.Decline(id);
  },
  async resumeIncident(id: string, confirm: boolean) {
    merge(await Tasks.ResumeIncident(id, confirm));
  },
  async fixPRIncident(id: string) {
    merge(await Tasks.FixPRIncident(id));
  },
  async addressPRFeedback(id: string) {
    merge(await Tasks.AddressPRFeedback(id));
  },
  async resolveIncident(id: string) {
    await Tasks.ResolveIncident(id);
  },
  async removeIncidentFolder(id: string, discard: boolean) {
    await Tasks.RemoveIncidentFolder(id, discard);
  },
  async removeFolder(session: string, discard: boolean) {
    await Sessions.RemoveFolder(session, discard);
    void refreshFolder(session);
  },
  async markIncidentRead(id: string) {
    await Tasks.MarkIncidentRead(id);
  },
};
