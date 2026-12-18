// The Inbox page: what delegations reported. A result, a review's findings,
// a question or a failure arrives once and stays until it is read.
import { useState } from "react";
import { Agent, Icon } from "./icons";
import { actions, message } from "./state";
import type { InboxItem, Proposal, State } from "./state";
import { since, useNow } from "./status";
import { providerName } from "./App";

// The count beside Inbox in the sidebar: what is unread, and what waits for a yes.
export function unreadCount(s: State): number {
  return s.inbox.filter((item) => !item.read).length + s.proposals.length;
}

// A delegation a session asked for. Nothing starts until the person says yes.
function Request({ s, proposal, now }: { s: State; proposal: Proposal; now: number }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const parent = s.sessions.find((one) => one.id === proposal.parent);
  const workspace = s.workspaces.find((w) => w.id === parent?.workspace);
  const from = [workspace?.name, parent?.title].filter(Boolean).join(" / ");
  const access = proposal.writes ? "Writes in a worktree of its own" : "Read only";
  // A mode the session asked for by name is part of what the yes is given to.
  const asked = s.providers.find((p) => p.id === proposal.provider)?.modes.find((m) => m.id === proposal.mode)?.label ?? proposal.mode;
  const mode = proposal.mode ? "Mode: " + asked : "";
  const meta = [from, providerName(s, proposal.provider), access, mode, since(proposal.createdMs, now) + " ago"].filter(Boolean).join(" · ");

  async function run(work: () => Promise<void>) {
    setBusy(true);
    setProblem("");
    try {
      await work();
    } catch (error) {
      setProblem(message(error));
      setBusy(false);
    }
  }

  return (
    <article className="card event">
      <Agent provider={proposal.provider} />
      <div>
        <h3 title={proposal.text}>{proposal.title} · Needs approval</h3>
        <p>{proposal.text}</p>
        <small>{meta}</small>
        <div className="buttons">
          <button type="button" className="solid" disabled={busy} onClick={() => void run(() => actions.approve(proposal.id))}>
            Approve
          </button>
          <button type="button" className="line deny" disabled={busy} onClick={() => void run(() => actions.decline(proposal.id))}>
            Decline
          </button>
        </div>
        {problem && (
          <p className="problem" role="alert">
            {problem}
          </p>
        )}
      </div>
    </article>
  );
}

// What a report says about its task, in the words the session list uses.
const outcomes: Record<string, string> = { result: "Complete", findings: "Findings", question: "Needs input", failure: "Failed" };

function Entry({ s, item, now }: { s: State; item: InboxItem; now: number }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const worker = s.sessions.find((one) => one.id === item.worker);
  const parent = s.sessions.find((one) => one.id === item.parent);
  const workspace = s.workspaces.find((w) => w.id === (worker ?? parent)?.workspace);
  const title = worker?.title ?? item.taskText.split("\n")[0];
  const from = [workspace?.name, parent?.title].filter(Boolean).join(" / ");
  const meta = [from, providerName(s, item.provider), since(item.createdMs, now) + " ago", item.read ? "" : "Unread"].filter(Boolean).join(" · ");

  async function run(work: () => Promise<void>) {
    setBusy(true);
    setProblem("");
    try {
      await work();
    } catch (error) {
      setProblem(message(error));
    }
    setBusy(false);
  }

  return (
    <article className="card event">
      <Agent provider={item.provider} />
      <div>
        <h3 title={item.taskText}>
          {title} · {outcomes[item.kind] ?? item.kind}
        </h3>
        <p>{item.text}</p>
        <small>{meta}</small>
        <div className="buttons">
          {worker && !worker.ended && (
            <button
              type="button"
              className="line"
              onClick={() => {
                // Opening the delegation from its report is reading the report.
                if (!item.read) void actions.markRead(item.id).catch(() => undefined);
                actions.pick(worker);
              }}
            >
              {item.kind === "question" ? "Review question" : "Open delegation"}
            </button>
          )}
          {item.retry && (
            <button type="button" className="line" disabled={busy} onClick={() => void run(() => actions.retry(item.task))}>
              Retry
            </button>
          )}
          {parent && !parent.ended && (
            <button type="button" className="line" onClick={() => actions.pick(parent)}>
              Open parent
            </button>
          )}
          {!item.read && (
            <button type="button" disabled={busy} onClick={() => void run(() => actions.markRead(item.id))}>
              Mark read
            </button>
          )}
        </div>
        {problem && (
          <p className="problem" role="alert">
            {problem}
          </p>
        )}
      </div>
    </article>
  );
}

export function Inbox({ s }: { s: State }) {
  const now = useNow();
  const [problem, setProblem] = useState("");
  const count = s.inbox.filter((item) => !item.read).length;
  const waiting = s.proposals.length;
  const empty = s.inbox.length === 0 && waiting === 0;
  const summary = [waiting ? waiting + " to approve" : "", count ? count + " unread" : ""].filter(Boolean).join(", ");
  return (
    <main>
      <div className="page">
        <div className="pagehead">
          <h1>
            Inbox <span>{empty ? "empty" : summary || "all read"}</span>
          </h1>
          <span className="gap" />
          {s.inbox.length > 0 && (
            <button type="button" className="line" disabled={!count} onClick={() => void actions.markAllRead().then(() => setProblem(""), (error) => setProblem(message(error)))}>
              <Icon name="check" />
              {count ? "Mark all read" : "All read"}
            </button>
          )}
        </div>
        <p>Requests to delegate, and the results, questions and failures of your delegations. Each arrives once.</p>
        {problem && (
          <p className="problem" role="alert">
            {problem}
          </p>
        )}
        {empty ? (
          <p>Nothing has been reported yet. Delegate a task from a session’s toolbar and what its worker reports arrives here.</p>
        ) : (
          <div className="inbox">
            {s.proposals.map((proposal) => (
              <Request key={"p" + proposal.id} s={s} proposal={proposal} now={now} />
            ))}
            {s.inbox.map((item) => (
              <Entry key={item.id} s={s} item={item} now={now} />
            ))}
          </div>
        )}
      </div>
    </main>
  );
}
