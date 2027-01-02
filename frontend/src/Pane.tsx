// One session on screen: who runs it, its conversation, and a box to send it
// a message.
import { useCallback, useEffect, useRef, useState } from "react";
import { Chats } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Agent, Icon } from "./icons";
import { actions, message, openingPrompts, useOnScreen } from "./state";
import type { Session, StartingSession, State } from "./state";
import { since, states, stateOf, useNow } from "./status";
import { providerName } from "./App";
import type { Dialog } from "./App";
import { delegatedBy } from "./Delegations";
import { Conversation } from "./conversation";
import { Chat } from "./Chat";
import { Opener } from "./Review";
import { Composer } from "./Composer";
import { Side, comparisonOf } from "./Compare";
import { GoalNotice } from "./Goal";
import { ClashNotice } from "./Clash";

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

function LegacyChat({ s, session }: { s: State; session: Session }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const workspace = s.workspaces.find((w) => w.id === session.workspace);
  const active = session.status === "working" || session.status === "blocked";
  async function recover() {
    setBusy(true);
    setProblem("");
    try {
      if (!workspace?.trusted) await actions.trustWorkspace(session.workspace);
      else await actions.recoverLegacy(session);
    } catch (error) {
      setProblem(message(error));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="callout" aria-label="Older Relay session">
      <h4>Running in an older Relay terminal</h4>
      <p>{session.resumable
        ? "Resume in chat stops the old terminal and reopens the saved conversation in this window."
        : "This session has no saved conversation ID. Its terminal is still running."}</p>
      {active && <p>Finish the current turn or answer the pending prompt in the old terminal first.</p>}
      {!workspace?.trusted && <p>Trust this folder before reopening the session in chat.</p>}
      {session.resumable && <div className="buttons">
        <button type="button" className="solid" disabled={busy || active || session.parked}
          onClick={() => void recover()}>{workspace?.trusted ? "Resume in chat" : "Trust this folder"}</button>
      </div>}
      {problem && <p className="problem" role="alert">{problem}</p>}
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

// updateFromMain is what the Update button asks the agent to do. Relay never
// merges by itself: the agent does, in its own folder, and resolves what clashes.
export function updateFromMain(main: string): string {
  return `Bring this branch up to date with ${main}: run \`git fetch origin ${main}\`, merge origin/${main} into this branch, and resolve any conflicts so that both sides' changes keep working. Then run the project's tests and tell me what changed and whether they pass.`;
}

// Behind says in the session's header how far its own folder is behind main,
// and asks the agent to catch up when the session is at rest.
function Behind({ s, session, view }: { s: State; session: Session; view: string }) {
  const folder = session.worktree ? s.folders[session.id] : undefined;
  const [sending, setSending] = useState(false);
  const [problem, setProblem] = useState("");
  useEffect(() => setProblem(""), [folder?.behind, folder?.pullAhead]);
  if (!folder || folder.behind <= 0 || !folder.main || session.ended) return null;
  const busy = session.status === "working" || session.status === "blocked";
  const sync = folder.pullAhead;
  const count = folder.behind === 1 ? "1 commit" : `${folder.behind} commits`;
  const label = sync ? "Local copy behind PR" : `${folder.behind} behind ${folder.main}`;
  const detail = sync
    ? `The pull request includes ${folder.main}. This folder still needs the remote commits.`
    : `origin/${folder.main} has ${count} this session’s folder doesn’t`;
  const action = sync ? "fast-forward this folder to the remote branch" : `merge ${folder.main} into this branch`;
  const title = busy ? "Available once the session is at rest" : `Ask ${providerName(s, session.provider)} to ${action}`;
  async function update(main: string) {
    setSending(true);
    setProblem("");
    try {
      await Chats.Send(view, sync
        ? "Fetch the current branch from origin and fast-forward this folder to its remote tip only if the folder is clean and the update is a fast-forward. Otherwise stop and tell me why. Do not reset, rebase or push."
        : updateFromMain(main));
    } catch (error) {
      setProblem(message(error));
    }
    setSending(false);
  }
  return (
    <>
      <span className="behind" title={problem || detail} role={problem ? "alert" : undefined}>
        {problem ? "Couldn’t send" : label}
      </span>
      <button type="button" className="line" disabled={sending || busy || !view || !session.live || session.parked} title={title} onClick={() => void update(folder.main)}>
        {sync ? "Sync folder" : `Update from ${folder.main}`}
      </button>
    </>
  );
}

// StaleNotice says when a session's folder started from a main branch that
// could not be fetched afresh, so its work may build on old code.
function StaleNotice({ s, session }: { s: State; session: Session }) {
  const folder = session.worktree ? s.folders[session.id] : undefined;
  const now = useNow(60000);
  if (!folder?.stale || session.ended) return null;
  const age = folder.startedMs > 0 ? ` Its newest commit is from ${since(folder.startedMs, now)} ago.` : "";
  return (
    <div className="callout approval" role="group" aria-label="Started from an older main">
      <h4>Started from an older {folder.main || "main"}</h4>
      <p>GitHub couldn’t be reached when this folder was made, so it started from {folder.main || "main"} as Git last fetched it.{age}</p>
    </div>
  );
}

// StartingPane renders the session shell and the person's first message on
// frame 0 while Sessions.Start prepares the worktree and launches the host.
export function StartingPane({ s, starting }: { s: State; starting: StartingSession }) {
  const provider = providerName(s, starting.provider);
  const workspace = s.workspaces.find((w) => w.id === starting.workspace);
  const branch = s.repos[starting.workspace]?.branch;
  return (
    <section className="pane" aria-label={starting.title}>
      <div className="panehead">
        <Agent provider={starting.provider} />
        <strong>{provider}</strong>
        <span className="muted">Starting</span>
        <span className="gap" />
      </div>
      <div className="chatbox">
        <div className="chat" role="log" aria-live="off" aria-label={`Conversation with ${provider}`} tabIndex={0}>
          <div className="col">
            <article className="item user">
              <div className="bubble">{starting.prompt}</div>
            </article>
            <div className="status" role="status">
              <span className="mark running">
                <i className="state running" aria-hidden="true" />
              </span>
              <span>Starting {provider}</span>
            </div>
          </div>
        </div>
      </div>
      <div className="composer">
        <div className="typed">
          <textarea className="field" rows={1} disabled placeholder={`Message ${provider}`} aria-label={`Message ${provider} in ${starting.title}`} value="" readOnly />
        </div>
        <div className="between">
          <span title={workspace?.path}>
            <Icon name={branch ? "branch" : "folder"} />
            {branch || workspace?.path}
          </span>
          <span>
            <Agent provider={starting.provider} />
            {provider}
          </span>
          <div className="right">
            <button type="button" className="solid send" aria-label="Send" disabled>
              <Icon name="up" width={2.2} />
            </button>
          </div>
        </div>
      </div>
    </section>
  );
}

export function Pane({ s, session, split, focused, open }: { s: State; session: Session; split: boolean; focused: boolean; open: (dialog: Dialog) => void }) {
  useOnScreen(session.id);
  const state = stateOf(session);
  // view is the open conversation, which the message box sends through. sent counts the messages sent from here.
  const [conversation] = useState(() => {
    const conv = new Conversation();
    const opening = openingPrompts.get(session.id);
    if (opening) {
      openingPrompts.delete(session.id);
      conv.addPending(opening.text, opening.hasAttachments);
    }
    return conv;
  });
  const unsent = s.unsent[session.id];
  useEffect(() => {
    if (unsent) conversation.clearPending();
  }, [conversation, unsent]);
  // The side panel reads the same conversation.
  const [view, setView] = useState("");
  const [sent, setSent] = useState(0);
  const openAddress = useCallback((address: string) => actions.openAddress(session.id, address), [session.id]);
  const settleChat = useRef<() => void>(() => {});
  const onComposerResize = useCallback(() => { settleChat.current(); }, []);
  // A blocked provider says what it waits for, in its status or in its report.
  const waitsFor = session.status === "blocked" ? session.message || session.asks : "";
  // A working delegation is marked as delegated in the list. Here it says what it does and for whom.
  const name = state === "worker" ? states.running.name : states[state].name;
  const detail = [name, waitsFor, delegatedBy(s, session)].filter(Boolean).join(" · ");
  const provider = providerName(s, session.provider);
  const comparison = comparisonOf(s, session.id);
  return (
    <section className="pane" aria-label={session.title}>
      <div className="panehead">
        <Agent provider={session.provider} />
        <strong>{provider}</strong>
        <span className="muted">{detail}</span>
        <span className="gap" />
        {session.update && (
          <span className="behind" title={`${provider} ${session.update} is installed. This session moves to it once you have left it for a while, carrying on its conversation.`}>
            Update ready
          </span>
        )}
        <Behind s={s} session={session} view={view} />
        {split && !focused && (
          <button type="button" className="line" onClick={() => actions.pick(session)}>
            Focus
          </button>
        )}
      </div>
      {comparison && <Side s={s} comparison={comparison} session={session} open={open} />}
      <Opener.Provider value={openAddress}>
        <Chat conversation={conversation} session={session} name={provider} focused={focused} view={view} sent={sent} onView={setView} settleRef={settleChat} gone={session.legacy ? <LegacyChat s={s} session={session} /> : session.live ? null : <Gone s={s} session={session} />} />
      </Opener.Provider>
      <StaleNotice s={s} session={session} />
      <ClashNotice s={s} session={session} view={view} />
      <LimitNotice s={s} session={session} open={open} />
      <GoalNotice s={s} session={session} />
      <Composer conversation={conversation} s={s} session={session} view={view} focused={focused} open={open} onSent={() => setSent((n) => n + 1)} onResize={onComposerResize} />
    </section>
  );
}
