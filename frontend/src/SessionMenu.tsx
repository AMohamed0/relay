// Context menus for sidebar sessions, Focus strip spots, and workspace folder headers.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Workspaces } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Icon } from "./icons";
import type { IconName } from "./icons";
import { actions, activeSession, message } from "./state";
import type { Session, State, Workspace } from "./state";
import type { Dialog } from "./App";

export type ContextMenuTarget =
  | { kind: "session"; session: Session; x: number; y: number; keyboard?: boolean; trigger: HTMLElement | null }
  | { kind: "workspace"; workspace: Workspace; x: number; y: number; keyboard?: boolean; trigger: HTMLElement | null };

type MenuEntry =
  | { kind: "sep"; key: string }
  | { kind: "item"; key: string; label: string; icon: IconName; danger?: boolean; run: () => void | Promise<unknown> };

const EDGE = 8;

function sessionEntries(s: State, session: Session, open: (dialog: Dialog) => void): MenuEntry[] {
  const current = activeSession(s);
  const isActive = s.screen === "workspace" && current?.id === session.id;
  const canSplit = s.screen === "workspace" && current != null && current.workspace === session.workspace && current.id !== session.id;
  const pinned = session.pinnedMs > 0;
  const entries: MenuEntry[] = [];

  if (!isActive) {
    entries.push({ kind: "item", key: "open", label: "Open", icon: "arrow", run: () => actions.pick(session) });
  }
  if (canSplit) {
    entries.push({ kind: "item", key: "split", label: "Open in split view", icon: "split", run: () => actions.openSplit(session) });
  }
  if (!session.live && !session.legacy) {
    entries.push({
      kind: "item",
      key: "resume",
      label: session.resumable ? "Resume" : "Start again",
      icon: "restart",
      run: () => (session.resumable ? actions.resume(session.id) : actions.restart(session.id)),
    });
  }
  entries.push({ kind: "item", key: "rename", label: "Rename…", icon: "pencil", run: () => open({ kind: "rename", session }) });
  entries.push({
    kind: "item",
    key: "pin",
    label: pinned ? "Unpin" : "Pin to top",
    icon: "pin",
    run: () => actions.pin(session.id, !pinned),
  });
  if (session.resumable) {
    entries.push({ kind: "item", key: "fork", label: "Fork conversation", icon: "branch", run: () => actions.fork(session.id) });
  }
  if (session.archived || !session.live) {
    entries.push({
      kind: "item",
      key: "archive",
      label: session.archived ? "Unarchive" : "Archive",
      icon: "inbox",
      run: () => actions.archive(session.id, !session.archived),
    });
  }

  const workflow: MenuEntry[] = [];
  if (!session.parent && !session.ended) {
    workflow.push({ kind: "item", key: "delegate", label: "Delegate task…", icon: "delegate", run: () => open({ kind: "delegate", session }) });
  }
  workflow.push({
    kind: "item",
    key: "handoff",
    label: session.parked ? "Review return…" : "Hand off…",
    icon: "handoff",
    run: () => open({ kind: "handoff", session, back: session.parked }),
  });
  if (!session.parked) {
    workflow.push({ kind: "item", key: "checkpoint", label: "Save checkpoint…", icon: "history", run: () => open({ kind: "checkpoint", session }) });
  }
  if (workflow.length > 0) {
    entries.push({ kind: "sep", key: "sep-workflow" }, ...workflow);
  }

  entries.push(
    { kind: "sep", key: "sep-files" },
    {
      kind: "item",
      key: "reveal",
      label: "Reveal in Finder",
      icon: "folder",
      run: () => (session.worktree && !session.task ? Workspaces.RevealSession(session.id) : Workspaces.Reveal(session.workspace, session.worktree ? session.task : "")),
    },
  );
  if (s.vscode) {
    entries.push({
      kind: "item",
      key: "vscode",
      label: "Open in VS Code",
      icon: "outside",
      run: () => Workspaces.OpenInVSCode(session.id, ""),
    });
  }

  entries.push(
    { kind: "sep", key: "sep-end" },
    {
      kind: "item",
      key: "end",
      label: session.live ? "End session…" : "End session",
      icon: "x",
      danger: true,
      run: () => (session.live ? open({ kind: "end", session }) : actions.end(session.id)),
    },
  );

  return entries;
}

function workspaceEntries(s: State, workspace: Workspace, open: (dialog: Dialog) => void): MenuEntry[] {
  const expanded = !s.closed.includes(workspace.id);
  return [
    { kind: "item", key: "new", label: "New session", icon: "compose", run: () => actions.openWorkspace(workspace.id) },
    { kind: "item", key: "fold", label: expanded ? "Collapse" : "Expand", icon: expanded ? "down" : "right", run: () => actions.fold(workspace.id) },
    { kind: "item", key: "reveal", label: "Reveal in Finder", icon: "folder", run: () => Workspaces.Reveal(workspace.id, "") },
    { kind: "sep", key: "sep-remove" },
    { kind: "item", key: "remove", label: "Remove workspace…", icon: "x", danger: true, run: () => open({ kind: "forget", workspace }) },
  ];
}

// anchorFor computes menu coordinates when opened from the keyboard (ContextMenu / Shift+F10).
export function anchorFor(el: HTMLElement): { x: number; y: number } {
  const rect = el.getBoundingClientRect();
  return { x: Math.round(rect.left + Math.min(rect.width / 2, 48)), y: Math.round(rect.bottom + 2) };
}

export function ContextMenu({ menu, s, open, close }: { menu: ContextMenuTarget | null; s: State; open: (dialog: Dialog) => void; close: (restoreFocus?: boolean) => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ left: number; top: number; ready: boolean }>({ left: 0, top: 0, ready: false });
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState("");

  // Refresh the target from current state so live updates stay accurate while the menu is open.
  const liveSession = menu?.kind === "session" ? s.sessions.find((one) => one.id === menu.session.id && !one.ended) : undefined;
  const liveWorkspace = menu?.kind === "workspace" ? s.workspaces.find((one) => one.id === menu.workspace.id) : undefined;
  const missing = menu != null && (menu.kind === "session" ? !liveSession : !liveWorkspace);

  useEffect(() => {
    if (missing) close(false);
  }, [missing, close]);

  useEffect(() => {
    setBusy("");
    setProblem("");
  }, [menu]);

  useLayoutEffect(() => {
    if (!menu || !ref.current) return;
    const rect = ref.current.getBoundingClientRect();
    const maxLeft = Math.max(EDGE, window.innerWidth - rect.width - EDGE);
    const maxTop = Math.max(EDGE, window.innerHeight - rect.height - EDGE);
    setPos({
      left: Math.max(EDGE, Math.min(menu.x, maxLeft)),
      top: Math.max(EDGE, Math.min(menu.y, maxTop)),
      ready: true,
    });
  }, [menu, problem]);

  useEffect(() => {
    if (!menu) return;
    const node = ref.current;
    if (node) {
      if (menu.keyboard) node.querySelector<HTMLButtonElement>('[role="menuitem"]:not(:disabled)')?.focus();
      else node.focus();
    }
    const onPointerDown = (event: MouseEvent) => {
      if (ref.current?.contains(event.target as Node)) return;
      close(false);
    };
    const onDismiss = () => close(false);
    const onScroll = (event: Event) => {
      if (ref.current?.contains(event.target as Node)) return;
      close(false);
    };
    window.addEventListener("mousedown", onPointerDown, true);
    window.addEventListener("resize", onDismiss);
    window.addEventListener("blur", onDismiss);
    window.addEventListener("scroll", onScroll, true);
    return () => {
      window.removeEventListener("mousedown", onPointerDown, true);
      window.removeEventListener("resize", onDismiss);
      window.removeEventListener("blur", onDismiss);
      window.removeEventListener("scroll", onScroll, true);
    };
  }, [menu, close]);

  if (!menu || missing) return null;

  const entries = menu.kind === "session" ? sessionEntries(s, liveSession!, open) : workspaceEntries(s, liveWorkspace!, open);
  const label = menu.kind === "session" ? `Actions for ${liveSession!.title}` : `Actions for ${liveWorkspace!.name}`;

  async function choose(entry: Extract<MenuEntry, { kind: "item" }>) {
    if (busy) return;
    setProblem("");
    try {
      const result = entry.run();
      if (result && typeof (result as Promise<unknown>).then === "function") {
        setBusy(entry.key);
        await result;
      }
      close(false);
    } catch (error) {
      setBusy("");
      setProblem(message(error));
    }
  }

  function onKeyDown(event: React.KeyboardEvent<HTMLDivElement>) {
    const items = [...(ref.current?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:not(:disabled)') ?? [])];
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      close(true);
      return;
    }
    if (event.key === "Tab") {
      event.preventDefault();
      close(true);
      return;
    }
    if (items.length === 0) return;
    const at = items.indexOf(document.activeElement as HTMLButtonElement);
    if (event.key === "ArrowDown") {
      event.preventDefault();
      items[(at + 1) % items.length]?.focus();
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      items[(at <= 0 ? items.length : at) - 1]?.focus();
    } else if (event.key === "Home") {
      event.preventDefault();
      items[0]?.focus();
    } else if (event.key === "End") {
      event.preventDefault();
      items[items.length - 1]?.focus();
    }
  }

  return createPortal(
    <div
      ref={ref}
      className="contextmenu"
      role="menu"
      tabIndex={-1}
      aria-label={label}
      style={{ left: pos.left, top: pos.top, visibility: pos.ready ? "visible" : "hidden" }}
      onKeyDown={onKeyDown}
      onContextMenu={(event) => event.preventDefault()}
    >
      {entries.map((entry) =>
        entry.kind === "sep" ? (
          <hr key={entry.key} role="separator" />
        ) : (
          <button
            key={entry.key}
            type="button"
            role="menuitem"
            className={entry.danger ? "deny" : undefined}
            disabled={busy !== ""}
            onClick={() => void choose(entry)}
          >
            <Icon name={entry.icon} />
            <span>{entry.label}</span>
          </button>
        ),
      )}
      {problem && (
        <p className="problem" role="alert">
          {problem}
        </p>
      )}
    </div>,
    document.body,
  );
}
