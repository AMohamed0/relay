// How a session's state is named and drawn. Every state has its own shape,
// so colour is never the only cue.
import { useEffect, useState } from "react";
import { Icon } from "./icons";
import type { IconName } from "./icons";
import type { Session } from "./state";

export type StateKey = "running" | "background" | "checking" | "worker" | "waiting" | "approval" | "done" | "idle" | "starting" | "parked" | "exited" | "lost" | "failed";

type Look = {
  name: string;
  hint: string;
  // shape is the design's class for the mark.
  shape: "running" | "worker" | "waiting" | "approval" | "done" | "idle" | "parked" | "lost";
  glyph?: IconName;
  // word is shown beside the mark in the session list, for states that need the person.
  word?: string;
};

export const states: Record<StateKey, Look> = {
  running: { name: "Working", hint: "The provider is in a turn", shape: "running" },
  background: { name: "Working", hint: "Something it started is still running", shape: "running" },
  checking: { name: "Checking its goal", hint: "Another model compares the result with the goal", shape: "running" },
  worker: { name: "Delegated", hint: "A delegation is working on its task", shape: "worker" },
  waiting: { name: "Needs input", hint: "Waiting for your answer", shape: "waiting", word: "Reply" },
  approval: { name: "Needs approval", hint: "The provider asks before it runs something", shape: "approval", word: "Approval" },
  done: { name: "Complete", hint: "The last turn finished", shape: "done", glyph: "check", word: "Done" },
  idle: { name: "Ready", hint: "Waiting for a message", shape: "idle" },
  starting: { name: "Starting", hint: "The provider has not reported yet", shape: "idle" },
  parked: { name: "Parked", hint: "Handed its work to another session", shape: "parked", glyph: "pause", word: "Parked" },
  exited: { name: "Exited", hint: "The program ended. Resume to carry on", shape: "parked", glyph: "pause", word: "Exited" },
  lost: { name: "Stopped", hint: "The program ended unexpectedly", shape: "lost", glyph: "alert", word: "Stopped" },
  failed: { name: "Error", hint: "The provider reported an error", shape: "lost", glyph: "alert", word: "Error" },
};

export function stateOf(session: Session): StateKey {
  if (!session.live) {
    const crashed = session.signal != null || (session.exitCode != null && session.exitCode !== 0);
    return crashed ? "lost" : "exited";
  }
  // A session that handed its work on is parked, whatever its program reports.
  if (session.parked) return "parked";
  if (session.goal?.state === "checking" && (session.status === "done" || session.status === "idle")) return "checking";
  switch (session.status) {
    case "working":
      return session.parent ? "worker" : "running";
    case "blocked":
      return session.kind === "permission" ? "approval" : "waiting";
    case "done":
      if (session.background) return session.parent ? "worker" : "background";
      return "done";
    case "idle":
      return "idle";
    case "error":
      return "failed";
    default:
      return "starting";
  }
}

// needsYou means a session goes no further until the person answers it.
export function needsYou(session: Session): boolean {
  const state = stateOf(session);
  return state === "approval" || state === "waiting";
}

export function StatusMark({ state, word = false }: { state: StateKey; word?: boolean }) {
  const look = states[state];
  return (
    <span className={"mark " + look.shape}>
      <i aria-hidden="true" className={"state " + look.shape}>
        {look.glyph && <Icon name={look.glyph} className="symbol" width={2.4} />}
      </i>
      {word && look.word && <em>{look.word}</em>}
    </span>
  );
}

// since says how long ago something happened, as the session list shows it.
export function since(ms: number, now: number): string {
  const seconds = Math.max(0, Math.floor((now - ms) / 1000));
  if (seconds < 60) return seconds + "s";
  if (seconds < 3600) return Math.floor(seconds / 60) + "m";
  if (seconds < 86400) return Math.floor(seconds / 3600) + "h";
  return Math.floor(seconds / 86400) + "d";
}

// useNow re-renders its caller as time passes, so ages stay true.
export function useNow(everyMs = 15000): number {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), everyMs);
    return () => clearInterval(timer);
  }, [everyMs]);
  return now;
}
