// Two sessions in folders of their own can change the same file without either
// knowing, until someone has to merge them. Each says so while it is early, and
// can be asked to look at the other's branch. Relay itself merges nothing.
import { useEffect, useState } from "react";
import { Chats } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { providerName } from "./App";
import { comparisonOf } from "./Compare";
import { actions, message } from "./state";
import type { Session, State } from "./state";

type Clash = { other: Session; files: string[]; key: string };

// apart reports whether two sessions work on their own, each in its own folder. A worker's changes
// go to the session that delegated them, and the two sides of a comparison are meant to overlap.
function apart(s: State, a: Session, b: Session): boolean {
  if (a.id === b.id || a.workspace !== b.workspace || !b.worktree || a.worktree === b.worktree) return false;
  if (b.ended || b.archived || a.parent === b.id || b.parent === a.id) return false;
  const comparison = comparisonOf(s, a.id);
  return !comparison || comparison !== comparisonOf(s, b.id);
}

// clashesOf lists the sessions that changed files this one changed too, the most files first.
export function clashesOf(s: State, session: Session): Clash[] {
  const mine = session.worktree && !session.ended && !session.archived ? s.folders[session.id]?.pending : undefined;
  if (!mine?.length) return [];
  return s.sessions
    .filter((other) => apart(s, session, other))
    .map((other) => {
      const files = (s.folders[other.id]?.pending ?? []).filter((path) => mine.includes(path));
      // The same for both sessions, and new once another file joins.
      return { other, files, key: JSON.stringify([[session.id, other.id].sort(), files]) };
    })
    .filter((clash) => clash.files.length > 0 && !s.settled.includes(clash.key))
    .sort((a, b) => b.files.length - a.files.length);
}

// A file's name can hold anything, and goes into a message.
const plain = (text: string) => "`" + text.replace(/[\p{Cc}\p{Zl}\p{Zp}`]/gu, "?") + "`";

// compareWith is what the button asks the agent to do.
export function compareWith(other: Session, files: string[]): string {
  const named = files.slice(0, 20).map(plain).join(", ") + (files.length > 20 ? ` and ${files.length - 20} more` : "");
  return `Another session, ${plain(other.title)}, has changed files that you changed too: ${named}. Its work is on the branch ${plain(other.branch)}, in the folder ${plain(other.worktree)}. Read what it changed in those files, uncommitted edits included, and compare that with your own changes. Don’t change anything yet, in its folder or in yours. Tell me whether the two clash, and how to put them together so that both keep working.`;
}

export function ClashNotice({ s, session, view }: { s: State; session: Session; view: string }) {
  const [sending, setSending] = useState(false);
  const [problem, setProblem] = useState("");
  const unread = s.sessions.filter((other) => apart(s, session, other) && s.folders[other.id] === undefined).map((other) => other.id).join(" ");
  useEffect(() => {
    if (session.worktree && unread) for (const id of unread.split(" ")) void actions.refreshFolder(id);
  }, [session.worktree, unread]);
  const clashes = clashesOf(s, session);
  const clash = clashes[0];
  useEffect(() => setProblem(""), [clash?.key]);
  if (!clash) return null;
  const { other, files, key } = clash;
  const busy = session.status === "working" || session.status === "blocked";
  const name = providerName(s, session.provider);
  async function ask() {
    setSending(true);
    setProblem("");
    try {
      await Chats.Send(view, compareWith(other, files));
      actions.settle(key);
    } catch (error) {
      setProblem(message(error));
    }
    setSending(false);
  }
  return (
    <div className="callout approval clash" role="group" aria-label="Changed in two sessions">
      <h4>Changed in two sessions</h4>
      <p>
        <button type="button" className="link" onClick={() => actions.pick(other)}>
          {other.title}
        </button>{" "}
        has changed {files.length === 1 ? "a file" : `${files.length} files`} this session changed too:{" "}
        <span className="paths" title={files.join("\n")}>{files.slice(0, 3).join(", ")}</span>
        {files.length > 3 && ` and ${files.length - 3} more`}.
        {clashes.length > 1 && ` ${clashes.length === 2 ? "1 other session shares" : `${clashes.length - 1} other sessions share`} files with this one too.`}
      </p>
      <div className="buttons">
        <button type="button" className="solid" disabled={sending || busy || !view || !session.live || session.parked} title={busy ? "Available once the session is at rest" : undefined} onClick={() => void ask()}>
          Ask {name} to compare them
        </button>
        <button type="button" className="line" disabled={sending} onClick={() => actions.settle(key)}>
          Dismiss
        </button>
      </div>
      {problem && (
        <p className="problem" role="alert">
          {problem}
        </p>
      )}
    </div>
  );
}
