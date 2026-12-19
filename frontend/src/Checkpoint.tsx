// Checkpoints and handoffs in the window: the card in the inspector, the
// history, and the dialog where the person reads exactly what a handoff or a
// return would send before anything moves.
import { useEffect, useState } from "react";
import type { FormEvent } from "react";
import { Handoffs } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { HandoffPreview, Work } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Agent, Icon } from "./icons";
import { actions, message } from "./state";
import type { Session, State } from "./state";
import { Mini, providerName } from "./App";
import type { Dialog } from "./App";
import { Warning } from "./Modes";
import { Modal } from "./dialogs";

// workChanged asks every card and history on screen to read the work again.
const workChanged = () => window.dispatchEvent(new Event("relay:work-changed"));

// useWork reads where a session stands with its work, again whenever the
// session changes: a handoff, a new checkpoint's turn ending, a restart, or a
// checkpoint saved or acknowledged from this window.
function useWork(session: Session): Work | null {
  const [work, setWork] = useState<Work | null>(null);
  const [round, setRound] = useState(0);
  useEffect(() => {
    const again = () => setRound((n) => n + 1);
    window.addEventListener("relay:work-changed", again);
    return () => window.removeEventListener("relay:work-changed", again);
  }, []);
  useEffect(() => {
    let current = true;
    Handoffs.Work(session.id).then(
      (read) => current && setWork(read),
      () => current && setWork(null),
    );
    return () => {
      current = false;
    };
  }, [session.id, session.changedMs, session.parked, session.status, session.live, round]);
  return work;
}

export function CheckpointCard({ s, session, open }: { s: State; session: Session; open: (dialog: Dialog) => void }) {
  const work = useWork(session);
  const [acknowledging, setAcknowledging] = useState(false);
  const [problem, setProblem] = useState("");
  if (!work) return null;

  async function acknowledge(number: number) {
    setAcknowledging(true);
    setProblem("");
    try {
      await Handoffs.Acknowledge(session.id, number);
      workChanged();
    } catch (error) {
      setProblem(message(error));
    }
    setAcknowledging(false);
  }
  const points = work.checkpoints;
  const latest = points.at(-1);
  // The trail names each provider the work passed through, in order.
  const trail = points.map((point) => point.provider).filter((provider, index, all) => provider !== all[index - 1]);
  const holder = s.sessions.find((one) => one.id === work.holder);
  return (
    <section className="card point">
      <div className="between">
        <h3>{latest ? "Checkpoint " + latest.number : "Checkpoint"}</h3>
        {latest && <Mini icon="history" label="Checkpoint history" onClick={() => open({ kind: "history", session })} />}
      </div>
      {trail.length > 1 && (
        <div className="trail">
          {trail.map((provider, index) => (
            <span key={index} style={{ display: "contents" }}>
              {index > 0 && <Icon name="arrow" />}
              <Agent provider={provider} /> {providerName(s, provider)}
            </span>
          ))}
        </div>
      )}
      <p>{latest ? latest.next || latest.objective : "No checkpoint yet. Relay puts one together from Git when the work is handed off."}</p>
      {work.holds && work.pending > 0 && <p>This session was handed checkpoint {work.pending} and has yet to acknowledge it.</p>}
      {!work.holds && <p>Handed to {holder ? `${providerName(s, holder.provider)} in “${holder.title}”` : "another session"}. This session is parked.</p>}
      <div className="actions">
        {work.holds && work.pending > 0 && (
          <button type="button" className="solid" disabled={acknowledging} onClick={() => void acknowledge(work.pending)}>
            Acknowledge checkpoint {work.pending}
          </button>
        )}
        {work.holds ? (
          <>
            <button type="button" className="line" onClick={() => open({ kind: "checkpoint", session })}>
              <Icon name="check" />
              Save checkpoint
            </button>
            <button type="button" className="line" onClick={() => open({ kind: "handoff", session })}>
              <Icon name="handoff" />
              Hand off
            </button>
          </>
        ) : (
          !session.ended && (
            <button type="button" className="solid" onClick={() => open({ kind: "handoff", session, back: true })}>
              <Icon name="handoff" />
              Review return
            </button>
          )
        )}
      </div>
      {problem && (
        <p role="alert" className="problem">
          {problem}
        </p>
      )}
    </section>
  );
}

// CheckpointDialog saves what this session has done so far, so whoever continues the work starts from it.
export function CheckpointDialog({ session, close }: { session: Session; close: () => void }) {
  const [next, setNext] = useState("");
  const [objective, setObjective] = useState("");
  const [decisions, setDecisions] = useState("");
  const [tests, setTests] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !next.trim()) return;
    setBusy(true);
    setProblem("");
    try {
      await Handoffs.SaveCheckpoint({ session: session.id, objective: objective.trim(), decisions: decisions.trim(), tests: tests.trim(), next: next.trim() });
      workChanged();
      close();
    } catch (error) {
      setProblem(message(error));
      setBusy(false);
    }
  }

  return (
    <Modal title="Save checkpoint" close={close}>
      <form id="checkpoint" onSubmit={submit}>
        <p>{session.title}</p>
        <label>
          Next
          <textarea name="next" required autoFocus placeholder="What whoever continues should do first, and how to tell it is done." value={next} onChange={(event) => setNext(event.target.value)} />
        </label>
        <label>
          Objective (optional)
          <input name="objective" autoComplete="off" value={objective} onChange={(event) => setObjective(event.target.value)} />
        </label>
        <label>
          Decisions (optional)
          <textarea name="decisions" placeholder="Choices made so far and why." value={decisions} onChange={(event) => setDecisions(event.target.value)} />
        </label>
        <label>
          Tests (optional)
          <input name="tests" autoComplete="off" placeholder="What was run and what it showed" value={tests} onChange={(event) => setTests(event.target.value)} />
        </label>
        {problem && (
          <p className="problem" role="alert">
            {problem}
          </p>
        )}
        <div className="buttons">
          <button type="button" onClick={close}>
            Cancel
          </button>
          <button type="submit" className="solid" disabled={busy || !next.trim()}>
            Save checkpoint
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function HistoryDialog({ s, session, close }: { s: State; session: Session; close: () => void }) {
  const work = useWork(session);
  const points = [...(work?.checkpoints ?? [])].reverse();
  return (
    <Modal title="Checkpoint history" close={close}>
      {work && points.length === 0 && <p>No checkpoints yet.</p>}
      {points.map((point) => (
        <div className="snapshot" key={point.number}>
          <b className="flex">
            <Agent provider={point.provider} />
            Checkpoint {point.number} · {providerName(s, point.provider)}
            {point.assembled ? " · put together by Relay" : ""}
          </b>
          <p>{point.next || point.objective}</p>
          {point.tests && <p className="muted">{point.tests}</p>}
        </div>
      ))}
      <div className="buttons">
        <button type="button" className="line" onClick={close}>
          Done
        </button>
      </div>
    </Modal>
  );
}

// HandoffDialog previews a handoff to a new session of another provider, or
// with back a return to this session, and carries it out only on a yes.
export function HandoffDialog({ s, session, back, close }: { s: State; session: Session; back: boolean; close: () => void }) {
  const choices = s.providers.filter((p) => p.installed);
  const [provider, setProvider] = useState((choices.find((p) => p.id !== session.provider) ?? choices[0])?.id ?? "");
  const chosen = choices.find((p) => p.id === provider);
  const [mode, setMode] = useState("");
  // An empty model or effort means the receiving provider's default.
  const [model, setModel] = useState("");
  const [effort, setEffort] = useState("");
  const [title, setTitle] = useState("");
  const [preview, setPreview] = useState<HandoffPreview | null>(null);
  const [agreed, setAgreed] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [warning, setWarning] = useState(false);
  const modes = chosen?.modes.filter((m) => !m.open || provider === "codex") ?? [];
  const pickedMode = modes.find((m) => m.id === mode || (!mode && !m.open && m.id === s.modes[provider])) ?? modes[0];

  async function read(confirmedOpen = false) {
    if (!back && pickedMode?.open && !confirmedOpen) { setWarning(true); return; }
    setBusy(true);
    setProblem("");
    setAgreed(false);
    try {
      setPreview(back ? await Handoffs.PreviewReturn(session.id) : await Handoffs.Preview({ confirmedOpen, session: session.id, provider, mode: pickedMode?.id ?? "", model, effort, title: title.trim() }));
    } catch (error) {
      setPreview(null);
      setProblem(message(error));
    }
    setBusy(false);
  }

  // A return has nothing to choose, so its preview is read at once.
  useEffect(() => {
    if (back) void read();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  async function approve() {
    if (!preview) return;
    setBusy(true);
    setProblem("");
    try {
      await actions.approveHandoff(preview.id);
      close();
    } catch (error) {
      // What was read may no longer be what would be sent: the yes is taken back.
      setAgreed(false);
      setProblem(message(error));
      setBusy(false);
    }
  }

  const sender = preview ? s.sessions.find((one) => one.id === preview.sender) : session;
  const from = sender ? providerName(s, sender.provider) : "";
  const to = preview ? providerName(s, preview.provider) : (chosen?.name ?? "");
  const workspace = s.workspaces.find((w) => w.id === session.workspace);
  return (
    <Modal title={back ? "Return to " + providerName(s, session.provider) : "Review handoff"} close={close} wide={!!preview}>
      <p>
        {workspace?.name} / {session.title}
      </p>
      {warning && pickedMode?.confirm && <Warning mode={pickedMode} onCancel={() => setWarning(false)} onAccept={() => { setWarning(false); void read(true); }} />}
      {!back && !preview && !warning && (
        <>
          <div className="seg" role="group" aria-label="Hand off to">
            {choices.map((p) => (
              <button
                type="button"
                key={p.id}
                aria-pressed={p.id === provider}
                onClick={() => {
                  setProvider(p.id);
                  setMode("");
                  setModel("");
                  setEffort("");
                }}
              >
                <Agent provider={p.id} />
                {p.name}
              </button>
            ))}
          </div>
          {chosen && pickedMode && (
            <label>
              What {chosen.name} may do without asking
              <select value={pickedMode.id} onChange={(event) => setMode(event.target.value)}>
                {modes.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.label}
                  </option>
                ))}
              </select>
            </label>
          )}
          {chosen && chosen.models.length > 0 && (
            <label>
              Model
              <select value={model} onChange={(event) => setModel(event.target.value)}>
                <option value="">Default model</option>
                {chosen.models.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.name}
                  </option>
                ))}
              </select>
            </label>
          )}
          {chosen && chosen.efforts.length > 0 && (
            <label>
              Effort
              <select value={effort} onChange={(event) => setEffort(event.target.value)}>
                <option value="">Default effort</option>
                {chosen.efforts.map((e) => (
                  <option key={e} value={e}>
                    {e}
                  </option>
                ))}
              </select>
            </label>
          )}
          <label>
            Title (optional)
            <input value={title} autoComplete="off" placeholder={session.title} onChange={(event) => setTitle(event.target.value)} />
          </label>
        </>
      )}
      {preview && (
        <>
          <div className="transfer">
            <div className="flex">
              <Agent provider={sender?.provider ?? ""} />
              <div>
                <b>{from}</b>
                <small>Holds the work now</small>
              </div>
            </div>
            <Icon name="arrow" />
            <div className="flex">
              <Agent provider={preview.provider} />
              <div>
                <b>{to}</b>
                <small>{back ? "Held it before" : "A new session"}</small>
              </div>
            </div>
          </div>
          <div className="between">
            <strong>{preview.checkpoint ? "Checkpoint " + preview.checkpoint : "No checkpoint"}</strong>
            <small>{preview.branch || "No branch"}</small>
          </div>
          <pre className="packet" tabIndex={0} aria-label="What will be sent">
            {preview.text}
          </pre>
          <p>Only this text is sent. {to} works in the same folder{!back && pickedMode ? " with " + pickedMode.label : ""}.</p>
          <label className="accept">
            <input type="checkbox" checked={agreed} onChange={(event) => setAgreed(event.target.checked)} />
            <span>
              Release {from}’s write access, keep its session parked and allow {to} to continue in this folder.
            </span>
          </label>
        </>
      )}
      {!preview && busy && <p role="status">Reading the work as it is now.</p>}
      {problem && (
        <p className="problem" role="alert">
          {problem}
        </p>
      )}
      <div className="buttons">
        <button type="button" onClick={close}>
          Cancel
        </button>
        {preview ? (
          <>
            {problem && (
              <button type="button" className="line" disabled={busy} onClick={() => void read()}>
                Preview again
              </button>
            )}
            <button type="button" className="solid" disabled={!agreed || busy} onClick={() => void approve()}>
              {back ? "Return with checkpoint " + preview.checkpoint : "Continue in " + to}
            </button>
          </>
        ) : (
          !back && (
            <button type="button" className="solid" autoFocus disabled={busy || !chosen || warning} onClick={() => void read()}>
              Preview handoff
            </button>
          )
        )}
        {back && !preview && problem && (
          <button type="button" className="line" disabled={busy} onClick={() => void read()}>
            Preview again
          </button>
        )}
      </div>
    </Modal>
  );
}
