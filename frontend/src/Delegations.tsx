// How delegations show beside ordinary sessions: a worker sits under the
// session that delegated to it, and the inspector lists a session's tasks
// or, on a worker, leads back to its parent.
import { useEffect, useState } from "react";
import { Events } from "@wailsio/runtime";
import { RelayInboxChanged } from "../bindings/events";
import { Tasks } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Agent, Icon } from "./icons";
import type { IconName } from "./icons";
import { actions, message } from "./state";
import type { Session, State, Task } from "./state";

// nested puts each worker straight after the session that delegated to it,
// ordering top-level sessions by the newest activity in each group.
// A worker whose parent has been ended stands on its own.
export function nested(rows: Session[]): { session: Session; child: boolean }[] {
  const shown = new Set(rows.map((one) => one.id));
  const own = (one: Session) => one.parent !== "" && shown.has(one.parent);
  const groups = rows
    .filter((one) => !own(one))
    .map((top) => {
      const children = rows.filter((one) => one.parent === top.id);
      const latest = children.reduce((max, one) => Math.max(max, one.changedMs), top.changedMs);
      return { top, children, latest };
    });
  // Pinned sessions come first, in the order they were pinned.
  const pinned = (one: Session) => (one.pinnedMs > 0 ? one.pinnedMs : Infinity);
  groups.sort((a, b) => pinned(a.top) - pinned(b.top) || b.latest - a.latest || b.top.createdMs - a.top.createdMs || a.top.id.localeCompare(b.top.id));
  return groups.flatMap(({ top, children }) => [{ session: top, child: false }, ...children.map((session) => ({ session, child: true }))]);
}

// delegatedBy says who gave a worker its task, or nothing for an ordinary session.
export function delegatedBy(s: State, session: Session): string {
  const parent = session.parent && s.sessions.find((one) => one.id === session.parent);
  return parent ? "Delegated by " + parent.title : "";
}

// How a task's state is named and drawn, with the marks the session list
// uses. As there, a word stands beside the mark only when the task is over
// or needs the person.
const looks: Record<string, { name: string; shape: string; glyph?: IconName; word?: string }> = {
  queued: { name: "Starting", shape: "idle" },
  running: { name: "Working", shape: "worker" },
  awaiting_input: { name: "Needs input", shape: "waiting", word: "Reply" },
  completed: { name: "Complete", shape: "done", glyph: "check", word: "Done" },
  failed: { name: "Failed", shape: "lost", glyph: "alert", word: "Failed" },
  not_started: { name: "Not started", shape: "lost", glyph: "alert", word: "Not started" },
};

// What the inspector says on a worker about the task it was given.
const progress: Record<string, string> = {
  queued: "Starting on its task.",
  running: "Working on its task. Its question or result goes to Inbox.",
  awaiting_input: "It asked a question and waits for the answer in this session.",
  completed: "Result sent to Inbox.",
  failed: "It reported that it could not do the task.",
  not_started: "Its program never started.",
};

function Linked({ session }: { session: Session }) {
  return (
    <button type="button" className="linked" aria-label={"Open " + session.title} title={"Open " + session.title} onClick={() => actions.pick(session)}>
      <Agent provider={session.provider} />
      <span>{session.title}</span>
      <Icon name="right" />
    </button>
  );
}

function TaskLine({ s, task }: { s: State; task: Task }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const look = looks[task.state] ?? looks.queued;
  const worker = s.sessions.find((one) => one.id === task.worker);
  const title = worker?.title ?? task.text.split("\n")[0];
  const mark = (
    <span className={"mark " + look.shape}>
      <i aria-hidden="true" className={"state " + look.shape}>
        {look.glyph && <Icon name={look.glyph} className="symbol" width={2.4} />}
      </i>
      {look.word && <em>{look.word}</em>}
    </span>
  );
  async function retry() {
    setBusy(true);
    setProblem("");
    try {
      await actions.retry(task.id);
    } catch (error) {
      setProblem(message(error));
    }
    setBusy(false);
  }
  return (
    <>
      {worker && !worker.ended ? (
        <button type="button" className="linked" aria-label={`Open ${title} · ${look.name}`} title={`Open ${title} · ${look.name}`} onClick={() => actions.pick(worker)}>
          <Agent provider={task.provider} />
          <span>{title}</span>
          {mark}
          <Icon name="right" />
        </button>
      ) : (
        // Its session was ended, so there is nothing left to open.
        <div className="linked" title={look.name}>
          <Agent provider={task.provider} />
          <span>{title}</span>
          {mark}
        </div>
      )}
      {(task.state === "failed" || task.state === "not_started") && (
        <button type="button" className="tiny" disabled={busy} aria-label={"Retry " + title} onClick={() => void retry()}>
          <Icon name="restart" />
          Retry
        </button>
      )}
      {problem && (
        <p className="problem" role="alert">
          {problem}
        </p>
      )}
    </>
  );
}

// Delegations is the inspector's card for a session that delegated tasks, or
// for a session that works on one.
export function Delegations({ s, session }: { s: State; session: Session }) {
  // A worker's task is one of its parent's.
  const owner = session.parent || session.id;
  const [tasks, setTasks] = useState<Task[]>([]);
  useEffect(() => {
    let current = true;
    const read = () =>
      void Tasks.Delegated(owner).then(
        (found) => current && setTasks(found),
        // The card keeps what it shows until the next change brings a fresh list.
        () => undefined,
      );
    read();
    // Go says whenever a task changes, whoever changed it.
    const off = Events.On(RelayInboxChanged, read);
    return () => {
      current = false;
      off();
    };
  }, [owner]);

  if (session.parent) {
    const parent = s.sessions.find((one) => one.id === session.parent && !one.ended);
    const task = tasks.find((one) => one.id === session.task);
    // A task that was retried has moved on to another session.
    const state = task && task.worker !== session.id ? "A newer session took over this task." : task && progress[task.state];
    const reported = task?.worker === session.id && ["awaiting_input", "completed", "failed"].includes(task.state);
    return (
      <section className="card">
        <h3>Delegation</h3>
        {state && <p>{state}</p>}
        {reported && (
          <button type="button" className="tiny" onClick={() => actions.show("inbox")}>
            View Inbox
            <Icon name="right" />
          </button>
        )}
        {parent && (
          <>
            <div className="owner">Parent session</div>
            <Linked session={parent} />
          </>
        )}
      </section>
    );
  }
  if (tasks.length === 0) return null;
  return (
    <section className="card">
      <h3>Delegations</h3>
      {tasks.map((task) => (
        <TaskLine key={task.id} s={s} task={task} />
      ))}
    </section>
  );
}
