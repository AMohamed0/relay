// The Focus view gives the window to one conversation: the sidebar becomes a
// strip of icons with their states, and the inspector becomes one line in the
// toolbar.
import { useEffect, useState } from "react";
import type { ReactNode } from "react";
import { changesOf } from "./Inspector";
import { inCharge } from "./Allowance";
import { usePull } from "./PullRequest";
import { Agent, Icon } from "./icons";
import type { IconName } from "./icons";
import { actions, placeOf, sessionsIn } from "./state";
import type { Session, State } from "./state";
import { StatusMark, needsYou, stateOf, states } from "./status";
import { delegatedBy, nested } from "./Delegations";
import { home, pages } from "./pages";
import type { Page } from "./pages";
import type { Dialog } from "./App";
import { anchorFor } from "./SessionMenu";
import type { ContextMenuTarget } from "./SessionMenu";
import "./focus.css";

// Name is what an icon stands for, shown beside it while it is pointed at or reached by keyboard.
type Name = { title: string; more: string; top: number };

type Tell = (name: Name | null) => void;

function Spot({
  title,
  more = "",
  on = false,
  menuOpen = false,
  tell,
  onClick,
  onContextMenu,
  onKeyDown,
  children,
}: {
  title: string;
  more?: string;
  on?: boolean;
  menuOpen?: boolean;
  tell: Tell;
  onClick: () => void;
  onContextMenu?: (event: React.MouseEvent<HTMLButtonElement>) => void;
  onKeyDown?: (event: React.KeyboardEvent<HTMLButtonElement>) => void;
  children: ReactNode;
}) {
  const show = (at: HTMLElement) => {
    const box = at.getBoundingClientRect();
    tell({ title, more, top: box.top + box.height / 2 });
  };
  return (
    <button
      type="button"
      className={"spot" + (on ? " on" : "") + (menuOpen ? " menu-open" : "")}
      aria-label={[title, more].filter(Boolean).join(" · ")}
      aria-current={on || undefined}
      onMouseEnter={(event) => show(event.currentTarget)}
      onMouseLeave={() => tell(null)}
      onFocus={(event) => event.currentTarget.matches(":focus-visible") && show(event.currentTarget)}
      onBlur={() => tell(null)}
      onClick={() => {
        tell(null);
        onClick();
      }}
      onContextMenu={onContextMenu}
      onKeyDown={onKeyDown}
    >
      {children}
    </button>
  );
}

function PageSpot({ s, page, tell }: { s: State; page: Page; tell: Tell }) {
  const count = page.badge?.(s) ?? 0;
  const note = page.note?.(s) ?? "";
  return (
    <Spot title={page.label} more={[count > 0 && count + (page === home ? " waiting on you" : " unread"), note].filter(Boolean).join(" · ")} on={s.screen === page.id} tell={tell} onClick={() => actions.show(page.id)}>
      <Icon name={page.icon} />
      {(count > 0 || note) && <i className={count > 0 ? "dot" : "dot new"} aria-hidden="true" />}
    </Spot>
  );
}

function PlainSpot({ icon, title, tell, onClick }: { icon: IconName; title: string; tell: Tell; onClick: () => void }) {
  return (
    <Spot title={title} tell={tell} onClick={onClick}>
      <Icon name={icon} />
    </Spot>
  );
}

// listed is what the strip shows of a workspace: what the sidebar lists, and in a folded one only
// the sessions that wait for the person.
function listed(s: State, workspace: string): Session[] {
  const rows = nested(sessionsIn(s, workspace).filter((one) => !one.archived)).map((row) => row.session);
  return s.closed.includes(workspace) ? rows.filter(needsYou) : rows;
}

export function Strip({ s, open, menu, onMenu }: { s: State; open: (dialog: Dialog) => void; menu: ContextMenuTarget | null; onMenu: (target: ContextMenuTarget) => void }) {
  const [name, setName] = useState<Name | null>(null);
  const menuSessionId = menu?.kind === "session" ? menu.session.id : "";
  const groups = s.workspaces.map((workspace) => ({ workspace, sessions: listed(s, workspace.id) })).filter((one) => one.sessions.length > 0);
  return (
    <aside className="strip" aria-label="Sessions">
      <nav>
        <PageSpot s={s} page={home} tell={setName} />
        <PlainSpot icon="compose" title="New session" tell={setName} onClick={actions.newSession} />
        <PlainSpot icon="search" title="Search" tell={setName} onClick={() => open({ kind: "search" })} />
        {pages.map((page) => page !== home && <PageSpot key={page.id} s={s} page={page} tell={setName} />)}
      </nav>
      <div className="spots" onScroll={() => setName(null)}>
        {groups.map(({ workspace, sessions }) => (
          <div className="spotgroup" role="group" aria-label={workspace.name} key={workspace.id}>
            {sessions.map((session) => {
              const state = stateOf(session);
              const from = delegatedBy(s, session);
              const more = state === "worker" && from ? [from, workspace.name] : [states[state].name, workspace.name, from];
              const on = s.screen === "workspace" && s.workspace === session.workspace && placeOf(s, s.workspace).active === session.id;
              return (
                <Spot
                  key={session.id}
                  title={session.title}
                  more={more.filter(Boolean).join(" · ")}
                  on={on}
                  menuOpen={menuSessionId === session.id}
                  tell={setName}
                  onClick={() => actions.pick(session)}
                  onContextMenu={(event) => {
                    event.preventDefault();
                    event.stopPropagation();
                    setName(null);
                    onMenu({ kind: "session", session, x: event.clientX, y: event.clientY, trigger: event.currentTarget });
                  }}
                  onKeyDown={(event) => {
                    if (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10")) {
                      event.preventDefault();
                      setName(null);
                      const at = anchorFor(event.currentTarget);
                      onMenu({ kind: "session", session, x: at.x, y: at.y, keyboard: true, trigger: event.currentTarget });
                    }
                  }}
                >
                  <Agent provider={session.provider} />
                  <StatusMark state={state} />
                </Spot>
              );
            })}
          </div>
        ))}
      </div>
      <PlainSpot icon="settings" title="Settings" tell={setName} onClick={() => open({ kind: "settings" })} />
      {name && (
        <div className="spotname" role="presentation" style={{ top: name.top }}>
          <b>{name.title}</b>
          {name.more && <small>{name.more}</small>}
        </div>
      )}
    </aside>
  );
}

function PullFact({ session, task, own }: { session: Session; task: string; own: string }) {
  const { read } = usePull(session.workspace, task, own);
  const pull = read?.pull;
  // Another task's pull request is not this session's.
  if (!pull || (pull.ownerTask && !pull.linked)) return null;
  const state = pull.state === "MERGED" ? "merged" : pull.state === "CLOSED" ? "closed" : "";
  const parts = [
    pull.failing > 0 && { text: pull.failing + " failing", tone: "red" },
    pull.pending > 0 && { text: pull.pending + " pending", tone: "amber" },
    pull.passing > 0 && { text: pull.passing + " passing", tone: "" },
  ].filter((part) => part !== false);
  return (
    <button type="button" className="fact" title={pull.title} onClick={() => actions.inspector(true)}>
      <b>PR #{pull.number}</b>
      {state || !parts.length ? <span>{state || "open"}</span> : parts.map((part) => <span key={part.text} className={part.tone}>{part.text}</span>)}
    </button>
  );
}

// Facts is the inspector in one line: what changed, how the pull request stands and what is left of
// the allowance. Each opens where the rest of it is.
export function Facts({ s, session }: { s: State; session: Session }) {
  useEffect(() => {
    if (session.worktree) void actions.refreshFolder(session.id);
  }, [session.id, session.worktree]);
  const files = changesOf(s, session);
  const added = files.reduce((sum, file) => sum + file.added, 0);
  const removed = files.reduce((sum, file) => sum + file.removed, 0);
  const branch = session.copied ? "" : session.branch || s.repos[session.workspace]?.branch;
  const allowance = inCharge(s, session);
  const limit = allowance?.known ? allowance : undefined;
  const reset = limit?.limits.find((one) => one.label === limit.label && ["In charge", "Blocking"].includes(one.role))?.reset;
  return (
    <div className="facts">
      {files.length > 0 && (
        <button
          type="button"
          className="fact"
          title={session.worktree ? "Changes" : "Shared checkout changes"}
          onClick={() => {
            if (!s.changes) actions.changes();
            actions.inspector(true);
          }}
        >
          <b>{files.length + (files.length === 1 ? " file" : " files")}</b>
          <span className="green">+{added}</span>
          <span className="red">−{removed}</span>
        </button>
      )}
      {!session.copied && (session.worktree || branch) && <PullFact key={session.id + "/" + branch} session={session} task={session.task} own={session.worktree && !session.task ? session.id : ""} />}
      {limit && (
        <button type="button" className="fact" title={limit.limit} onClick={() => actions.show("usage")}>
          <b className={limit.tone === "blocked" ? "red" : limit.tone === "low" ? "amber" : undefined}>{limit.left}</b>
          <span>
            left{reset && <span className="reset">, resets in {reset}</span>}
          </span>
        </button>
      )}
    </div>
  );
}
