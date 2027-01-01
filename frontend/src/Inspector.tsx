// The panel beside a session: what it is working on and what it changed.
import { useEffect, useState } from "react";
import { Workspaces } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { comparisonOf } from "./Compare";
import { Icon } from "./icons";
import { actions, message } from "./state";
import type { Session, State } from "./state";
import { since, useNow } from "./status";
import { providerName } from "./App";
import type { Dialog } from "./App";
import { CheckpointCard } from "./Checkpoint";
import { Delegations } from "./Delegations";
import { Allowance } from "./Allowance";
import { PullRequestCard } from "./PullRequest";

// twoTone sets the second half of a title in the muted colour, as the design does.
function TwoTone({ text }: { text: string }) {
  const words = text.split(" ");
  const cut = Math.ceil(words.length / 2);
  return (
    <>
      {words.slice(0, cut).join(" ")}
      {cut < words.length && <span> {words.slice(cut).join(" ")}</span>}
    </>
  );
}

// changesOf lists the files that count as a session's changes.
export function changesOf(s: State, session: Session) {
  // A session with a worktree of its own shows that folder's changes since it started, never the checkout's.
  return (session.worktree ? s.folders[session.id]?.files : s.repos[session.workspace]?.files) ?? [];
}

const kinds: Record<string, string> = { added: "new", untracked: "new", deleted: "deleted", renamed: "renamed" };

export function Inspector({ s, session, open }: { s: State; session: Session; open: (dialog: Dialog) => void }) {
  const now = useNow();
  const provider = s.providers.find((p) => p.id === session.provider);
  const mode = provider?.modes.find((m) => m.id === session.mode)?.label ?? session.mode;
  const readOnly = session.mode === "plan" || session.mode === "read-only";
  const repo = s.repos[session.workspace];
  const folder = session.worktree ? s.folders[session.id] : undefined;
  const files = changesOf(s, session);
  // What a session did in a private copy is put into the project when it is kept, and after that when asked.
  const waiting = session.copied && !comparisonOf(s, session.id) ? (folder?.waiting ?? []).length : undefined;
  const [putting, setPutting] = useState(false);
  async function put() {
    setPutting(true);
    await arrange(() => actions.putChanges(session.id));
    setPutting(false);
  }
  useEffect(() => {
    if (session.worktree) void actions.refreshFolder(session.id);
  }, [session.id, session.worktree]);
  const [problem, setProblem] = useState("");
  const [discarding, setDiscarding] = useState(false);
  const [removing, setRemoving] = useState(false);
  async function remove() {
    setProblem("");
    setRemoving(true);
    try {
      await actions.removeFolder(session.id, discarding);
      setDiscarding(false);
    } catch (error) {
      const text = message(error);
      if (text.includes("Remove it anyway")) setDiscarding(true);
      setProblem(text);
    }
    setRemoving(false);
  }
  async function reveal() {
    setProblem("");
    try {
      // A worker that writes is shown its own worktree, the folder named above the button.
      if (session.worktree && !session.task) await Workspaces.RevealSession(session.id);
      else await Workspaces.Reveal(session.workspace, session.worktree ? session.task : "");
    } catch (error) {
      setProblem(message(error));
    }
  }
  async function arrange(work: () => Promise<unknown>) {
    setProblem("");
    try {
      await work();
    } catch (error) {
      setProblem(message(error));
    }
  }
  async function openInVSCode() {
    setProblem("");
    try {
      await Workspaces.OpenInVSCode(session.id, "");
    } catch (error) {
      setProblem(message(error));
    }
  }
  return (
    <aside className="inspect" aria-label="Task inspector">
      <section className="card">
        <div className="between">
          <h3>Task</h3>
          <small>{session.id.slice(0, 8)}</small>
        </div>
        <h2>
          <TwoTone text={session.title} />
        </h2>
        <div className="owner">
          <Icon name={readOnly ? "eye" : "pencil"} />
          {providerName(s, session.provider)} · {mode}
        </div>
        <div className="actions">
          <button type="button" className="line" onClick={() => open({ kind: "rename", session })}>
            Rename
          </button>
          <button type="button" className="line" aria-pressed={session.pinnedMs > 0} onClick={() => void arrange(() => actions.pin(session.id, session.pinnedMs === 0))}>
            {session.pinnedMs > 0 ? "Unpin" : "Pin"}
          </button>
          {(session.archived || !session.live) && (
            <button type="button" className="line" onClick={() => void arrange(() => actions.archive(session.id, !session.archived))}>
              {session.archived ? "Unarchive" : "Archive"}
            </button>
          )}
          <button type="button" className="line deny" onClick={() => open({ kind: "end", session })}>
            End session
          </button>
        </div>
      </section>
      <section className="card">
        {files.length ? (
          <button type="button" className="fold" aria-expanded={s.changes} onClick={actions.changes}>
            <h3>{session.worktree ? "Changes" : "Shared checkout changes"}</h3>
            <span className="gap" />
            <small>{files.length + (files.length === 1 ? " file" : " files")}</small>
            <Icon name="down" />
          </button>
        ) : (
          <h3>{session.worktree ? "Changes" : "Shared checkout changes"}</h3>
        )}
        {session.worktree && folder === undefined ? (
          <p>Reading this session’s folder.</p>
        ) : session.worktree && folder === null ? (
          <p>This session’s folder can’t be read. It may have been moved or removed.</p>
        ) : !session.worktree && !repo?.repository ? (
          <p>This folder is not a Git repository, so changes are not tracked.</p>
        ) : files.length === 0 ? (
          <p>No files changed.</p>
        ) : (
          s.changes && files.map((file) => (
            <button type="button" className="file" key={file.path} title={"Show changes in " + file.path} onClick={() => open({ kind: "diff", workspace: session.workspace, path: file.path, session: session.worktree ? session.id : undefined, opener: session.id })}>
              <Icon name="file" />
              <span className="name"><bdi>{file.path}</bdi></span>
              <span className="gap" />
              {kinds[file.kind] && <span className="kind">{kinds[file.kind]}</span>}
              <span className="green">+{file.added}</span>
              <span className="red">−{file.removed}</span>
            </button>
          ))
        )}
        {waiting !== undefined && folder && (waiting > 0 || files.length > 0) && (
          <div className="putin">
            <span>{waiting === 0 ? "All of it is in your project." : waiting === 1 ? "1 change isn’t in your project yet." : `${waiting} changes aren’t in your project yet.`}</span>
            {waiting > 0 && (
              <button type="button" className="line" disabled={putting} onClick={() => void put()}>
                Put in project
              </button>
            )}
          </div>
        )}
      </section>
      {!session.copied && (session.worktree || repo?.branch) && (
        <PullRequestCard key={session.id + "/" + (session.branch || repo?.branch)} workspace={session.workspace} task={session.task} own={session.worktree && !session.task ? session.id : ""} sessions={s.sessions} />
      )}
      <section className="card">
        <div className="between">
          <h3>Session</h3>
        </div>
        <dl>
          <dt>Started</dt>
          <dd>{since(session.createdMs, now)} ago</dd>
          {session.version && (
            <>
              <dt>Version</dt>
              <dd className="code" title={`${providerName(s, session.provider)} ${session.version}` + (session.update ? `, moving to ${session.update} once you have left this session for a while` : "")}>
                {session.version}
                {session.update && ` · ${session.update} ready`}
              </dd>
            </>
          )}
          <dt>Tokens</dt>
          <dd className="code" title={session.spent.tokens ? `${session.spent.inputTokens.toLocaleString()} input including cache reads, ${session.spent.outputTokens.toLocaleString()} output` : "No token counts reported yet"}>
            {session.spent.tokens || "Not reported"}
          </dd>
          <dt>API cost</dt>
          <dd title={session.spent.cost ? (session.provider === "claude" ? "API cost reported by Claude Code" : "Estimated at standard API rates. Ranges use the selected model with and without cache hits for older turns.") : "No price is available for this session’s reported usage."}>
            {session.spent.cost || "Unavailable"}
          </dd>
          {!session.copied && (
            <>
              <dt>Branch</dt>
              <dd className="code">{session.branch || repo?.branch || "None"}</dd>
            </>
          )}
          <dt>Folder</dt>
          <dd className="code" title={session.worktree || s.workspaces.find((w) => w.id === session.workspace)?.path}>
            {session.worktree || s.workspaces.find((w) => w.id === session.workspace)?.path}
          </dd>
        </dl>
        <div className="actions">
          <button type="button" className="line" onClick={() => void reveal()}>
            Reveal in Finder
          </button>
          {s.vscode && (
            <button type="button" className="line" onClick={() => void openInVSCode()}>
              Open in VS Code
            </button>
          )}
          {session.worktree && !session.task && folder && (
            <button type="button" className="line deny" disabled={removing} onClick={() => void remove()}>
              {discarding ? "Remove and discard changes" : "Remove folder"}
            </button>
          )}
        </div>
        {problem && (
          <p role="alert" className="problem">
            {problem}
          </p>
        )}
      </section>
      <CheckpointCard s={s} session={session} open={open} />
      <Delegations s={s} session={session} />
      <Allowance s={s} session={session} />
    </aside>
  );
}
