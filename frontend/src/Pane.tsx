// One session on screen: who runs it, its conversation, and a box to send it
// a message.
import { useState } from "react";
import { Agent, Icon } from "./icons";
import { actions, message } from "./state";
import type { Session, State } from "./state";
import { states, stateOf } from "./status";
import { providerName } from "./App";
import type { Dialog } from "./App";
import { delegatedBy } from "./Delegations";
import { Conversation } from "./conversation";
import { Chat } from "./Chat";
import { Composer } from "./Composer";

// why says in plain words why a program is no longer running.
function why(session: Session): string {
  if (!session.terminal) return "Its program is not running. This happens after the Mac restarts.";
  if (session.signal != null) return `Its program was stopped by signal ${session.signal}.`;
  if (session.exitCode != null && session.exitCode !== 0) return `Its program ended with exit code ${session.exitCode}.`;
  return "Its program ended.";
}

function Gone({ s, session }: { s: State; session: Session }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const name = providerName(s, session.provider);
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
    <section className="callout" aria-label="Session stopped">
      <h4>Not running</h4>
      <p>
        {why(session)}{" "}
        {session.resumable
          ? `Resume starts ${name} again and carries on the same conversation.`
          : `${name} never reported a conversation to carry on, so starting again begins a new one in this session.`}
      </p>
      <div className="buttons">
        {session.resumable ? (
          <button type="button" className="solid" disabled={busy} onClick={() => void run(() => actions.resume(session.id))}>
            Resume
          </button>
        ) : (
          <button type="button" className="solid" disabled={busy} onClick={() => void run(() => actions.restart(session.id))}>
            Start again
          </button>
        )}
        <button type="button" className="line" disabled={busy} onClick={() => void run(() => actions.end(session.id))}>
          End session
        </button>
      </div>
      {problem && (
        <p className="problem" role="alert">
          {problem}
        </p>
      )}
    </section>
  );
}

// LimitNotice says when a session's provider is at the end of its allowance,
// and offers the handoff. Nothing moves until the person has read and
// approved it, unless they switched Autopilot on for the workspace.
function LimitNotice({ s, session, open }: { s: State; session: Session; open: (dialog: Dialog) => void }) {
  // Limits kept for one group of models are left out: Relay cannot tell which group a session draws on.
  const allowance = s.usage.find((one) => one.provider === session.provider && one.group === "" && one.known && (one.blocked || one.percent <= 5));
  if (!allowance || session.parked || session.ended) return null;
  const name = providerName(s, session.provider);
  const auto = s.workspaces.find((w) => w.id === session.workspace)?.autopilot ?? false;
  const title = allowance.blocked ? `${name} is out of allowance` : `${name} is almost out of allowance`;
  return (
    <div className={"callout " + (allowance.blocked ? "block" : "approval")} role="group" aria-label={title}>
      <h4>{title}</h4>
      <p>{allowance.why}</p>
      <div className="buttons">
        <button type="button" className="solid" onClick={() => open({ kind: "handoff", session })}>
          <Icon name="handoff" />
          Review handoff
        </button>
      </div>
      <small>{auto ? "Autopilot is on for this workspace: Relay hands this work on by itself once the session is at rest." : "Nothing is handed off without your approval."}</small>
    </div>
  );
}

export function Pane({ s, session, split, focused, open }: { s: State; session: Session; split: boolean; focused: boolean; open: (dialog: Dialog) => void }) {
  const state = stateOf(session);
  // view is the open conversation, which the message box sends through. sent counts the messages sent from here.
  const [conversation] = useState(() => new Conversation());
  const [view, setView] = useState("");
  const [sent, setSent] = useState(0);
  // A blocked provider says what it waits for, in its status or in its report.
  const waitsFor = session.status === "blocked" ? session.message || session.asks : "";
  // A working delegation is marked as delegated in the list. Here it says what it does and for whom.
  const name = state === "worker" ? states.running.name : states[state].name;
  const detail = [name, waitsFor, delegatedBy(s, session)].filter(Boolean).join(" · ");
  const provider = providerName(s, session.provider);
  return (
    <section className="pane" aria-label={session.title}>
      <div className="panehead">
        <Agent provider={session.provider} />
        <strong>{provider}</strong>
        <span className="muted">{detail}</span>
        <span className="gap" />
        {split && !focused && (
          <button type="button" className="line" onClick={() => actions.pick(session)}>
            Focus
          </button>
        )}
      </div>
      <Chat conversation={conversation} session={session} name={provider} focused={focused} view={view} sent={sent} onView={setView} gone={session.live ? null : <Gone s={s} session={session} />} />
      <LimitNotice s={s} session={session} open={open} />
      <Composer conversation={conversation} s={s} session={session} view={view} focused={focused} open={open} onSent={() => setSent((n) => n + 1)} />
    </section>
  );
}
