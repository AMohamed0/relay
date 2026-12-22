// The window: the sidebar of workspaces and sessions, the toolbar, and
// whatever the selected workspace shows.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import { Events } from "@wailsio/runtime";
import { RelayFocusSession } from "../bindings/events";
import { Agent, Icon, RelayMark } from "./icons";
import type { IconName } from "./icons";
import { actions, activeSession, placeOf, sessionsIn, useRelay } from "./state";
import type { Session, State, Workspace as Folder } from "./state";
import { StatusMark, since, stateOf, states, useNow } from "./status";
import { AboutDialog, SettingsDialog } from "./Settings";
import { Blank } from "./Blank";
import { CrashBanner } from "./CrashBanner";
import { Pane } from "./Pane";
import type { Conversation } from "./conversation";
import { Verdict, comparisonOf, partner } from "./Compare";
import { Inspector } from "./Inspector";
import { Facts, Strip } from "./Focus";
import { Pages } from "./Review";
import { DiffDialog, EndDialog, ForgetDialog, RenameDialog, ResumeDialog, SearchDialog, StatusDialog, WorkspaceDialog } from "./dialogs";
import { home, pages } from "./pages";
import type { Page } from "./pages";
import { CheckpointDialog, HandoffDialog, HistoryDialog } from "./Checkpoint";
import { DelegateDialog } from "./Delegate";
import { delegatedBy, nested } from "./Delegations";

// Which dialog is open, and for what.
export type Dialog =
  | { kind: "workspace" }
  | { kind: "forget"; workspace: Folder }
  | { kind: "search" }
  | { kind: "resume"; workspace: string; provider: string }
  | { kind: "settings" }
  | { kind: "status" }
  | { kind: "rename"; session: Session }
  | { kind: "end"; session: Session }
  | { kind: "diff"; workspace: string; path: string; session?: string; opener?: string }
  | { kind: "history"; session: Session }
  | { kind: "handoff"; session: Session; back?: boolean }
  | { kind: "delegate"; session: Session }
  | { kind: "checkpoint"; session: Session }
  | { kind: "about" }
  | null;

export function Mini({
  icon,
  label,
  on = false,
  disabled = false,
  spinning = false,
  onClick,
}: {
  icon: IconName;
  label: string;
  on?: boolean;
  disabled?: boolean;
  spinning?: boolean;
  onClick: () => void;
}) {
  const classes = ["mini", on ? "on" : "", spinning ? "spinning" : ""].filter(Boolean).join(" ");
  return (
    <button type="button" className={classes} disabled={disabled} aria-busy={spinning || undefined} aria-label={label} title={label} aria-pressed={on || undefined} onClick={() => onClick()}>
      <Icon name={icon} />
    </button>
  );
}

export function providerName(s: State, id: string): string {
  return s.providers.find((p) => p.id === id)?.name ?? id;
}

function SessionRow({ s, session, child, now }: { s: State; session: Session; child: boolean; now: number }) {
  const state = stateOf(session);
  const on = s.screen === "workspace" && s.workspace === session.workspace && placeOf(s, s.workspace).active === session.id;
  const branch = session.branch || s.repos[session.workspace]?.branch || "No branch";
  const pinned = session.pinnedMs > 0;
  const update = session.update ? `Update to ${session.update} ready` : "";
  const label = [session.title, providerName(s, session.provider), delegatedBy(s, session), states[state].name, pinned ? "Pinned" : "", update].filter(Boolean).join(" · ");
  return (
    <button type="button" className={"session" + (child ? " child" : "") + (pinned ? " pinned" : "") + (on ? " on" : "")} aria-label={label} title={label} aria-current={on || undefined} onClick={() => actions.pick(session)}>
      <Agent provider={session.provider} />
      <span className="st">
        <b>
          {pinned && <Icon name="pin" className="pin" />}
          {session.title}
        </b>
        <small>
          <span className="branch">{branch}</span> <span>· {since(session.changedMs, now)}</span>
          {update && <span className="update">· update ready</span>}
        </small>
      </span>
      <StatusMark state={state} word />
    </button>
  );
}

// Archived folds a workspace's archived sessions away at the end of its list.
function Archived({ s, sessions, now }: { s: State; sessions: Session[]; now: number }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" className="archivedline" aria-expanded={open} onClick={() => setOpen(!open)}>
        <Icon name="right" />
        Archived · {sessions.length}
      </button>
      {open && nested(sessions).map(({ session }) => <SessionRow key={session.id} s={s} session={session} child={false} now={now} />)}
    </>
  );
}

function PageLink({ s, page }: { s: State; page: Page }) {
  const count = page.badge?.(s) ?? 0;
  const note = page.note?.(s) ?? "";
  return (
    <button type="button" className={s.screen === page.id ? "on" : undefined} aria-current={s.screen === page.id ? "page" : undefined} onClick={() => actions.show(page.id)}>
      <Icon name={page.icon} />
      {page.label}
      {note && <span className="note">{note}</span>}
      {count > 0 && <span className="badge">{count}</span>}
    </button>
  );
}

function Sidebar({ s, open }: { s: State; open: (dialog: Dialog) => void }) {
  const now = useNow();
  const paper = s.theme === "paper";
  return (
    <aside className="rail" aria-label="Sessions">
      <div className="wordmark">
        <span className="lights" aria-hidden="true" />
        <RelayMark />
        Relay
        <span className="gap" />
        <Mini icon="panel" label="Hide sidebar" onClick={() => actions.rail(false)} />
      </div>
      <nav>
        <PageLink s={s} page={home} />
        <button type="button" onClick={actions.newSession}>
          <Icon name="compose" />
          New session<kbd>⌘ N</kbd>
        </button>
        <button type="button" onClick={() => open({ kind: "search" })}>
          <Icon name="search" />
          Search<kbd>⌘ K</kbd>
        </button>
        {pages.map((page) => page !== home && <PageLink key={page.id} s={s} page={page} />)}
      </nav>
      <div className="sectionTitle">Workspaces</div>
      <div className="groups">
        {s.workspaces.map((workspace) => {
          const expanded = !s.closed.includes(workspace.id);
          const all = sessionsIn(s, workspace.id);
          const rows = all.filter((one) => !one.archived);
          const archived = all.filter((one) => one.archived);
          return (
            <div className="group" key={workspace.id}>
              <div className="folderline">
                <button type="button" className="folder" aria-expanded={expanded} title={workspace.path} onClick={() => actions.fold(workspace.id)}>
                  <Icon name="right" />
                  <Icon name="folder" />
                  <span>{workspace.name}</span>
                </button>
                <button type="button" className="forget" aria-label={"Remove " + workspace.name + " from Relay"} title="Remove workspace" onClick={() => open({ kind: "forget", workspace })}>
                  <Icon name="x" />
                </button>
              </div>
              {expanded &&
                (rows.length ? (
                  nested(rows).map(({ session, child }) => <SessionRow key={session.id} s={s} session={session} child={child} now={now} />)
                ) : (
                  <button type="button" className={"emptylink" + (s.screen === "workspace" && workspace.id === s.workspace ? " on" : "")} onClick={() => actions.openWorkspace(workspace.id)}>
                    Open workspace
                  </button>
                ))}
              {expanded && archived.length > 0 && <Archived s={s} sessions={archived} now={now} />}
            </div>
          );
        })}
      </div>
      <button type="button" className="create" onClick={() => open({ kind: "workspace" })}>
        <Icon name="folderPlus" />
        New workspace
      </button>
      <div className="gap" />
      <div className="railfoot">
        <button type="button" className="appearance" aria-label="Switch theme" title="Switch theme" onClick={actions.theme}>
          <Icon name={paper ? "sun" : "moon"} />
          {paper ? "Paper" : "Midnight"}
          <Icon name="switch" />
        </button>
        <Mini icon="settings" label="Settings" onClick={() => open({ kind: "settings" })} />
        <Mini icon="pulse" label="Session status and motion" onClick={() => open({ kind: "status" })} />
      </div>
    </aside>
  );
}

function Toolbar({ s, open }: { s: State; open: (dialog: Dialog) => void }) {
  const page = pages.find((one) => one.id === s.screen);
  const session = page ? null : activeSession(s);
  const workspace = s.workspaces.find((w) => w.id === s.workspace);
  const place = placeOf(s, s.workspace);
  const review = session ? s.reviews[session.id] : undefined;
  const shown = (s.focus ? s.panel : s.inspector) && !review?.shown;
  const peers = session != null && sessionsIn(s, session.workspace).length > 1;
  return (
    <header className="toolbar">
      {!s.rail && !s.focus && (
        <>
          <span className="lights" aria-hidden="true" />
          <Mini icon="panel" label="Show sidebar" onClick={() => actions.rail(true)} />
        </>
      )}
      <div className="crumb">
        <Icon name="folder" />
        <span title={page ? undefined : workspace?.path}>{page ? "Relay" : (workspace?.name ?? "Relay")}</span>
        <Icon name="right" />
        <b>{page ? page.label : session ? session.title : workspace ? "New session" : "Welcome"}</b>
      </div>
      {session && s.focus && !s.panel && !place.split && <Facts key={session.id} s={s} session={session} />}
      <span className="gap" />
      {page && (
        <button type="button" className="line" onClick={() => actions.show("workspace")}>
          <Icon name="back" />
          Back to workspace
        </button>
      )}
      {session && (
        <>
          {!place.split && !session.parent && (
            <>
              <button type="button" className="pill" onClick={() => open({ kind: "delegate", session })}>
                <Icon name="delegate" />
                Delegate
              </button>
              <span className="separator" />
            </>
          )}
          {peers && <Mini icon="split" label={place.split ? "Close split" : "Split view"} on={place.split} onClick={actions.split} />}
          {review && <Mini icon="file" label={review.shown && !place.split ? "Hide page" : "Show page"} on={review.shown && !place.split} onClick={() => actions.page(session.id, !review.shown || place.split)} />}
          <Mini icon="inspector" label="Toggle inspector" on={shown && !place.split} onClick={() => actions.inspector()} />
        </>
      )}
      <Mini icon="focus" label={s.focus ? "Leave Focus" : "Focus view"} on={s.focus} onClick={actions.focus} />
    </header>
  );
}

// What the middle of the window shows before there is anything to work in.
function Welcome({ title, children }: { title: string; children: ReactNode }) {
  return (
    <main className="blank">
      <div className="welcome">
        <h1>{title}</h1>
        {children}
      </div>
    </main>
  );
}

function RetryStart() {
  const [retrying, setRetrying] = useState(false);
  const mounted = useRef(true);
  useEffect(
    () => () => {
      mounted.current = false;
    },
    [],
  );
  async function retry() {
    if (retrying) return;
    setRetrying(true);
    const started = Date.now();
    try {
      await actions.reload();
    } finally {
      const wait = Math.max(0, 340 - (Date.now() - started));
      if (wait > 0) await new Promise((resolve) => window.setTimeout(resolve, wait));
      if (mounted.current) setRetrying(false);
    }
  }
  return (
    <button type="button" className="solid" disabled={retrying} onClick={() => void retry()}>
      {retrying && (
        <span className="btn-spin" aria-hidden="true">
          <Icon name="restart" />
        </span>
      )}
      {retrying ? "Trying again…" : "Try again"}
    </button>
  );
}

function Workspace({ s, open }: { s: State; open: (dialog: Dialog) => void }) {
  const [conversation, setConversation] = useState<Conversation | null>(null);
  if (!s.loaded) {
    return (
      <Welcome title="Starting Relay">
        <p role="status">Connecting to the session runtime.</p>
      </Welcome>
    );
  }
  if (s.problem) {
    return (
      <Welcome title="Relay could not start">
        <p role="alert">{s.problem}</p>
        <RetryStart />
      </Welcome>
    );
  }
  const page = pages.find((one) => one.id === s.screen);
  if (page) return <page.Component s={s} open={open} />;
  const workspace = s.workspaces.find((w) => w.id === s.workspace);
  if (!workspace) {
    return (
      <Welcome title="Open a workspace">
        <p>A workspace is a folder Relay works in. Sessions you start there keep running when you close this window.</p>
        <button type="button" className="solid" onClick={() => open({ kind: "workspace" })}>
          New workspace
        </button>
      </Welcome>
    );
  }
  const session = activeSession(s);
  if (!session) return <Blank key={workspace.id} s={s} workspace={workspace} open={open} />;
  const place = placeOf(s, s.workspace);
  const others = sessionsIn(s, workspace.id).filter((one) => one.id !== session.id);
  // A split pairs the two sides of a comparison, a worker with its parent, and a parent with its first delegation, when it has one.
  const compared = partner(s, session);
  const peer = place.split ? (compared ?? others.find((one) => one.id === session.parent) ?? others.find((one) => one.parent === session.id) ?? others[0]) : undefined;
  const comparison = comparisonOf(s, session.id);
  const panes = (
    <main className="panes">
      <Pane key={session.id} s={s} session={session} split={peer != null} focused open={open} onConversation={setConversation} />
      {peer && <Pane key={peer.id} s={s} session={peer} split focused={false} open={open} />}
    </main>
  );
  return (
    <>
      {comparison ? (
        <div className="comparing">
          <Verdict s={s} comparison={comparison} />
          {panes}
        </div>
      ) : (
        panes
      )}
      {(s.focus ? s.panel : s.inspector) && !peer && !s.reviews[session.id]?.shown && <Inspector key={session.id} s={s} session={session} conversation={conversation} open={open} />}
    </>
  );
}

// sessionBeside is the session before or after the one on screen, in the order the sidebar lists them.
function sessionBeside(s: State, step: number): Session | undefined {
  if (!s.workspace) return undefined;
  const rows = nested(sessionsIn(s, s.workspace)).map((row) => row.session);
  if (rows.length === 0) return undefined;
  const at = rows.findIndex((one) => one.id === activeSession(s)?.id);
  if (at < 0) return step > 0 ? rows[0] : rows[rows.length - 1];
  return rows[(at + step + rows.length) % rows.length];
}

export function App() {
  const s = useRelay();
  const [dialog, setDialog] = useState<Dialog>(null);
  const close = () => setDialog(null);
  const latest = useRef(s);
  useEffect(() => {
    latest.current = s;
  }, [s]);

  // The New session form is ready to type into whenever it is what the window
  // shows: after another workspace is picked, and once a dialog over it has gone.
  useEffect(() => {
    if (!dialog) document.getElementById("firstMessage")?.focus();
  }, [dialog, s.workspace, s.screen]);

  // The theme and the motion setting live on the page itself, where the design's rules look for them.
  // They are set before any other effect runs: a session's screen reads its colours from the page
  // when the theme changes, and must find the new ones there.
  useLayoutEffect(() => {
    document.body.classList.toggle("light", s.theme === "paper");
    document.documentElement.classList.toggle("still", s.still);
  }, [s.theme, s.still]);

  // The window's menu owns the shortcuts and sends each choice here as a command.
  useEffect(() => {
    const off = Events.On("relay:command", (event) => {
      const now = latest.current;
      switch (String(event.data)) {
        case "settings":
          setDialog({ kind: "settings" });
          break;
        case "about":
          setDialog({ kind: "about" });
          break;
        case "check-updates":
          // The answer shows in Settings and About. With neither open, About opens to show it.
          setDialog((open) => (open?.kind === "settings" ? open : { kind: "about" }));
          window.dispatchEvent(new Event("relay:check-updates"));
          break;
        case "new-session":
          setDialog(null);
          actions.newSession();
          break;
        case "new-workspace":
          setDialog({ kind: "workspace" });
          break;
        case "search":
          setDialog({ kind: "search" });
          break;
        case "toggle-inspector":
          actions.inspector();
          break;
        case "toggle-focus":
          actions.focus();
          break;
        case "find":
          window.dispatchEvent(new Event("relay:find"));
          break;
        case "previous-session":
        case "next-session": {
          const target = sessionBeside(now, String(event.data) === "next-session" ? 1 : -1);
          if (target) actions.pick(target);
          break;
        }
      }
    });
    const offFocus = Events.On(RelayFocusSession, (event) => {
      const id = String(event.data ?? "");
      const target = latest.current.sessions.find((one) => one.id === id && !one.ended);
      if (target) actions.pick(target);
    });
    return () => {
      off();
      offFocus();
    };
  }, []);

  return (
    <>
      {s.focus ? <Strip s={s} open={setDialog} /> : s.rail && <Sidebar s={s} open={setDialog} />}
      <div className={s.focus ? "surface focused" : "surface"}>
        <Toolbar s={s} open={setDialog} />
        <CrashBanner />
        <div className="workspace">
          <Workspace s={s} open={setDialog} />
          <Pages s={s} />
        </div>
      </div>
      {dialog?.kind === "workspace" && <WorkspaceDialog close={close} />}
      {dialog?.kind === "search" && <SearchDialog s={s} close={close} />}
      {dialog?.kind === "resume" && <ResumeDialog s={s} workspace={dialog.workspace} provider={dialog.provider} close={close} />}
      {dialog?.kind === "settings" && <SettingsDialog close={close} />}
      {dialog?.kind === "status" && <StatusDialog s={s} close={close} />}
      {dialog?.kind === "rename" && <RenameDialog session={dialog.session} close={close} />}
      {dialog?.kind === "end" && <EndDialog session={dialog.session} close={close} />}
      {dialog?.kind === "forget" && <ForgetDialog s={s} workspace={dialog.workspace} close={close} />}
      {dialog?.kind === "diff" && <DiffDialog workspace={dialog.workspace} path={dialog.path} session={dialog.session} opener={s.vscode ? dialog.opener : undefined} close={close} />}
      {dialog?.kind === "history" && <HistoryDialog s={s} session={dialog.session} close={close} />}
      {dialog?.kind === "handoff" && <HandoffDialog s={s} session={dialog.session} back={dialog.back ?? false} close={close} />}
      {dialog?.kind === "delegate" && <DelegateDialog s={s} session={dialog.session} close={close} />}
      {dialog?.kind === "checkpoint" && <CheckpointDialog session={dialog.session} close={close} />}
      {dialog?.kind === "about" && <AboutDialog close={close} />}
    </>
  );
}
