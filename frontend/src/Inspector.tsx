// The panel beside a session: what it is working on and what it changed.
import { useState } from "react";
import { Workspaces } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Icon } from "./icons";
import { message } from "./state";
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

const kinds: Record<string, string> = { added: "new", untracked: "new", deleted: "deleted", renamed: "renamed" };

export function Inspector({ s, session, open }: { s: State; session: Session; open: (dialog: Dialog) => void }) {
  const now = useNow();
  const provider = s.providers.find((p) => p.id === session.provider);
  const mode = provider?.modes.find((m) => m.id === session.mode)?.label ?? session.mode;
  const readOnly = session.mode === "plan" || session.mode === "read-only";
  const repo = s.repos[session.workspace];
  // A worker that writes does so in a worktree of its own, which the workspace's status does not cover.
  const files = session.worktree ? [] : (repo?.files ?? []);
  const [problem, setProblem] = useState("");
  async function reveal() {
    setProblem("");
    try {
      // A worker that writes is shown its own worktree, the folder named above the button.
      await Workspaces.Reveal(session.workspace, session.worktree ? session.task : "");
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
          <button type="button" className="line deny" onClick={() => open({ kind: "end", session })}>
            End session
          </button>
        </div>
      </section>
      <section className="card">
        <div className="between">
          <h3>Changes</h3>
          <small>{files.length ? files.length + (files.length === 1 ? " file" : " files") : ""}</small>
        </div>
        {session.worktree ? (
          <p>This delegation writes in a worktree of its own. Its changes are not listed here.</p>
        ) : !repo?.repository ? (
          <p>This folder is not a Git repository, so changes are not tracked.</p>
        ) : files.length === 0 ? (
          <p>No files changed.</p>
        ) : (
          files.map((file) => (
            <button type="button" className="file" key={file.path} title={"Show changes in " + file.path} onClick={() => open({ kind: "diff", workspace: session.workspace, path: file.path })}>
              <Icon name="file" />
              <span className="name">{file.path}</span>
              <span className="gap" />
              {kinds[file.kind] && <span className="kind">{kinds[file.kind]}</span>}
              <span className="green">+{file.added}</span>
              <span className="red">−{file.removed}</span>
            </button>
          ))
        )}
      </section>
      {(session.worktree || repo?.branch) && (
        <PullRequestCard key={session.worktree || session.workspace + "/" + repo.branch} workspace={session.workspace} task={session.worktree ? session.task : ""} />
      )}
      <section className="card">
        <div className="between">
          <h3>Session</h3>
        </div>
        <dl>
          <dt>Started</dt>
          <dd>{since(session.createdMs, now)} ago</dd>
          <dt>Branch</dt>
          <dd className="code">{session.branch || repo?.branch || "None"}</dd>
          <dt>Folder</dt>
          <dd className="code" title={session.worktree || s.workspaces.find((w) => w.id === session.workspace)?.path}>
            {session.worktree || s.workspaces.find((w) => w.id === session.workspace)?.path}
          </dd>
        </dl>
        <div className="actions">
          <button type="button" className="line" onClick={() => void reveal()}>
            Reveal in Finder
          </button>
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
