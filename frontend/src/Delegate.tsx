// The Delegate dialog: hand a task from the session on screen to a new
// session of its own, which reports back into the Inbox.
import { useState } from "react";
import type { FormEvent } from "react";
import { Modal } from "./dialogs";
import { actions, message } from "./state";
import type { Session, State } from "./state";
import { providerName } from "./App";

export function DelegateDialog({ s, session, close }: { s: State; session: Session; close: () => void }) {
  const installed = s.providers.filter((p) => p.installed);
  // A second opinion is worth most from another tool, so that one is offered first.
  const [provider, setProvider] = useState((installed.find((p) => p.id !== session.provider) ?? installed[0])?.id ?? "");
  const [task, setTask] = useState("");
  const [writes, setWrites] = useState(false);
  // An empty model or effort means the provider's default, so it is the first choice.
  const [model, setModel] = useState("");
  const [effort, setEffort] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const workspace = s.workspaces.find((w) => w.id === session.workspace);
  const worker = s.providers.find((p) => p.id === provider);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!provider || !task.trim() || busy) return;
    setBusy(true);
    setProblem("");
    try {
      await actions.delegate({ session: session.id, provider, task, writes, model, effort });
      close();
    } catch (error) {
      setProblem(message(error));
      setBusy(false);
    }
  }

  return (
    <Modal title="Delegate a task" close={close}>
      <form id="task" onSubmit={submit}>
        <p>
          {providerName(s, session.provider)} · {session.title}
        </p>
        <label>
          Workspace
          <input name="project" readOnly value={workspace?.name ?? ""} />
        </label>
        <label>
          Provider
          <select
            name="provider"
            value={provider}
            onChange={(event) => {
              setProvider(event.target.value);
              setModel("");
              setEffort("");
            }}
          >
            {s.providers.map((p) => (
              <option key={p.id} value={p.id} disabled={!p.installed}>
                {p.installed ? p.name : p.name + " (not installed)"}
              </option>
            ))}
          </select>
        </label>
        {worker && worker.models.length > 0 && (
          <label>
            Model
            <select name="model" value={model} onChange={(event) => setModel(event.target.value)}>
              <option value="">Default model</option>
              {worker.models.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name}
                </option>
              ))}
            </select>
          </label>
        )}
        {worker && worker.efforts.length > 0 && (
          <label>
            Effort
            <select name="effort" value={effort} onChange={(event) => setEffort(event.target.value)}>
              <option value="">Default effort</option>
              {worker.efforts.map((e) => (
                <option key={e} value={e}>
                  {e}
                </option>
              ))}
            </select>
          </label>
        )}
        <label>
          Task and acceptance criteria
          <textarea name="task" maxLength={4000} required autoFocus placeholder="Describe the work and expected result." value={task} onChange={(event) => setTask(event.target.value)} />
        </label>
        <fieldset>
          <legend>Access</legend>
          <label>
            <input type="radio" name="access" checked={!writes} onChange={() => setWrites(false)} />
            Read only
          </label>
          <label>
            <input type="radio" name="access" checked={writes} onChange={() => setWrites(true)} />
            Write in its own worktree
          </label>
        </fieldset>
        <p>
          {writes
            ? "The delegation gets this task and a Git worktree and branch of its own to change files in. Questions and results go to Inbox. The parent keeps its session."
            : "The delegation gets this task and read-only access to the workspace. Questions and results go to Inbox. The parent keeps its session."}
        </p>
        {problem && (
          <p className="problem" role="alert">
            {problem}
          </p>
        )}
        <div className="buttons">
          <button type="button" onClick={close}>
            Cancel
          </button>
          <button type="submit" className="solid" disabled={busy || !provider || !task.trim()}>
            Delegate
          </button>
        </div>
      </form>
    </Modal>
  );
}
