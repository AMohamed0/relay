// The window: the sidebar of workspaces and sessions, the toolbar, and
// whatever the selected workspace shows.
import { memo, useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import { Events } from "@wailsio/runtime";
import { RelayFocusSession } from "../bindings/events";
import { Agent, Icon, RelayMark } from "./icons";
import type { IconName } from "./icons";
import { actions, activeSession, placeOf, sessionsIn, useRelay } from "./state";
import type { Session, State, Workspace as Folder } from "./state";
import { StatusMark, since, stateOf, states, useNow } from "./status";
import { AboutDialog, SettingsDialog } from "./Settings";
import { ThemeMenu } from "./Appearance";
import { colorsOf, dress } from "./look";
import { Blank } from "./Blank";
import { CrashBanner } from "./CrashBanner";
import { Pane, StartingPane } from "./Pane";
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
import { ContextMenu, anchorFor } from "./SessionMenu";
import type { ContextMenuTarget } from "./SessionMenu";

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

// Isolates the 15s relative clock tick so Sidebar and SessionRow don't re-render on every tick.
function RelativeTime({ ms }: { ms: number }) {
  const now = useNow();
  return <span>· {since(ms, now)}</span>;
}

const SessionRow = memo(function SessionRow({
  session,
  child,
  on,
  menuOpen,
  branch,
  providerLabel,
  delegatedLabel,
  onMenu,
}: {
  session: Session;
  child: boolean;
  on: boolean;
  menuOpen: boolean;
  branch: string;
  providerLabel: string;
  delegatedLabel: string;
  onMenu: (target: ContextMenuTarget) => void;
}) {
  const state = stateOf(session);
  const pinned = session.pinnedMs > 0;
  const update = session.update ? `Update to ${session.update} ready` : "";
  const label = [session.title, providerLabel, delegatedLabel, states[state].name, pinned ? "Pinned" : "", update].filter(Boolean).join(" · ");
  return (
    <button
      type="button"
      className={"session" + (child ? " child" : "") + (pinned ? " pinned" : "") + (on ? " on" : "") + (menuOpen ? " menu-open" : "")}
      aria-label={label}
      title={label}
      aria-current={on || undefined}
      onClick={() => actions.pick(session)}
      onContextMenu={(event) => {
        event.preventDefault();
        event.stopPropagation();
        onMenu({ kind: "session", session, x: event.clientX, y: event.clientY, trigger: event.currentTarget });
      }}
      onKeyDown={(event) => {
        if (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10")) {
          event.preventDefault();
          const at = anchorFor(event.currentTarget);
          onMenu({ kind: "session", session, x: at.x, y: at.y, keyboard: true, trigger: event.currentTarget });
        }
      }}
    >
      <Agent provider={session.provider} />
      <span className="st">
        <b>
          {pinned && <Icon name="pin" className="pin" />}
          {session.title}
        </b>
        <small>
          <span className="branch">{branch}</span> <RelativeTime ms={session.changedMs} />
          {update && <span className="update">· update ready</span>}
        </small>
      </span>
      <StatusMark state={state} word />
    </button>
  );
});

// Archived folds a workspace's archived sessions away at the end of its list.
function Archived({ s, sessions, menuSessionId, onMenu }: { s: State; sessions: Session[]; menuSessionId: string; onMenu: (target: ContextMenuTarget) => void }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" className="archivedline" aria-expanded={open} onClick={() => setOpen(!open)}>
        <Icon name="right" />
        Archived · {sessions.length}
      </button>
      {open &&
        nested(sessions).map(({ session }) => (
          <SessionRow
            key={session.id}
            session={session}
            child={false}
            on={s.screen === "workspace" && s.workspace === session.workspace && placeOf(s, s.workspace).active === session.id}
            menuOpen={menuSessionId === session.id}
            branch={session.copied ? "Private copy" : session.branch || s.repos[session.workspace]?.branch || "No branch"}
            providerLabel={providerName(s, session.provider)}
            delegatedLabel={delegatedBy(s, session)}
            onMenu={onMenu}
          />
        ))}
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

function Sidebar({ s, open, menu, onMenu }: { s: State; open: (dialog: Dialog) => void; menu: ContextMenuTarget | null; onMenu: (target: ContextMenuTarget) => void }) {
  const menuSessionId = menu?.kind === "session" ? menu.session.id : "";
  const menuWorkspaceId = menu?.kind === "workspace" ? menu.workspace.id : "";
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
                <button
                  type="button"
                  className={"folder" + (menuWorkspaceId === workspace.id ? " menu-open" : "")}
                  aria-expanded={expanded}
                  title={workspace.path}
                  onClick={() => actions.fold(workspace.id)}
                  onContextMenu={(event) => {
                    event.preventDefault();
                    event.stopPropagation();
                    onMenu({ kind: "workspace", workspace, x: event.clientX, y: event.clientY, trigger: event.currentTarget });
                  }}
                  onKeyDown={(event) => {
                    if (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10")) {
                      event.preventDefault();
                      const at = anchorFor(event.currentTarget);
                      onMenu({ kind: "workspace", workspace, x: at.x, y: at.y, keyboard: true, trigger: event.currentTarget });
                    }
                  }}
                >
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
                  nested(rows).map(({ session, child }) => (
                    <SessionRow
                      key={session.id}
                      session={session}
                      child={child}
                      on={s.screen === "workspace" && s.workspace === session.workspace && placeOf(s, s.workspace).active === session.id}
                      menuOpen={menuSessionId === session.id}
                      branch={session.copied ? "Private copy" : session.branch || s.repos[session.workspace]?.branch || "No branch"}
                      providerLabel={providerName(s, session.provider)}
                      delegatedLabel={delegatedBy(s, session)}
                      onMenu={onMenu}
                    />
                  ))
                ) : (
                  <button type="button" className={"emptylink" + (s.screen === "workspace" && workspace.id === s.workspace ? " on" : "")} onClick={() => actions.openWorkspace(workspace.id)}>
                    Open workspace
                  </button>
                ))}
              {expanded && archived.length > 0 && <Archived s={s} sessions={archived} menuSessionId={menuSessionId} onMenu={onMenu} />}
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
        <ThemeMenu s={s} settings={() => open({ kind: "settings" })} />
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
        <b>{page ? page.label : session ? session.title : workspace && s.starting?.workspace === workspace.id ? s.starting.title : workspace ? "New session" : "Welcome"}</b>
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
  if (!session) {
    if (s.starting?.workspace === workspace.id) {
      return (
        <main className="panes">
          <StartingPane s={s} starting={s.starting} />
        </main>
      );
    }
    return <Blank key={workspace.id} s={s} workspace={workspace} open={open} />;
  }
  const place = placeOf(s, s.workspace);
  const others = sessionsIn(s, workspace.id).filter((one) => one.id !== session.id);
  // A split pairs an explicitly chosen peer, the two sides of a comparison, a worker with its parent, or a parent with its first delegation.
  const pinnedPeer = place.peer ? others.find((one) => one.id === place.peer) : undefined;
  const compared = partner(s, session);
  const peer = place.split ? (pinnedPeer ?? compared ?? others.find((one) => one.id === session.parent) ?? others.find((one) => one.parent === session.id) ?? others[0]) : undefined;
  const comparison = comparisonOf(s, session.id);
  const panes = (
    <main className="panes">
      <Pane key={session.id} s={s} session={session} split={peer != null} focused open={open} />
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
      {(s.focus ? s.panel : s.inspector) && !peer && !s.reviews[session.id]?.shown && <Inspector key={session.id} s={s} session={session} open={open} />}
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
  const [menu, setMenu] = useState<ContextMenuTarget | null>(null);
  const menuRef = useRef<ContextMenuTarget | null>(null);
  menuRef.current = menu;
  const close = () => setDialog(null);
  const openMenu = useCallback((target: ContextMenuTarget) => setMenu(target), []);
  const closeMenu = useCallback((restoreFocus = false) => {
    const trigger = restoreFocus ? menuRef.current?.trigger : null;
    setMenu(null);
    if (trigger && trigger.isConnected) trigger.focus();
  }, []);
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
    dress(s);
    document.documentElement.classList.toggle("still", s.still);
  }, [s.theme, s.themes, s.wallpaper, s.own, s.show, s.cards, s.still]);
  const day = colorsOf(s).light;
  useEffect(() => {
    void actions.wallpaper(day);
  }, [s.wallpaper, s.own, s.still, day]);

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
      {s.focus ? <Strip s={s} open={setDialog} menu={menu} onMenu={openMenu} /> : s.rail && <Sidebar s={s} open={setDialog} menu={menu} onMenu={openMenu} />}
      <div className={s.focus ? "surface focused" : "surface"}>
        <Toolbar s={s} open={setDialog} />
        <CrashBanner />
        <div className="workspace">
          <Workspace s={s} open={setDialog} />
          <Pages s={s} />
        </div>
      </div>
      <ContextMenu menu={menu} s={s} open={setDialog} close={closeMenu} />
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
