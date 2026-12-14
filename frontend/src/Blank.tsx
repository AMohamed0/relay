// A workspace with no session on screen: choose a provider and say what it
// should work on.
import { useState } from "react";
import type { FormEvent } from "react";
import { Agent, Icon } from "./icons";
import { actions, message } from "./state";
import type { State, Workspace } from "./state";

export function Blank({ s, workspace }: { s: State; workspace: Workspace }) {
  const [prompt, setPrompt] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [connecting, setConnecting] = useState(false);
  const provider = s.providers.find((p) => p.id === s.provider && p.installed) ?? s.providers.find((p) => p.installed);

  async function connect() {
    setConnecting(true);
    setProblem("");
    try {
      await actions.connectAntigravity();
    } catch (error) {
      setProblem(message(error));
    }
    setConnecting(false);
  }
  const mode = provider?.modes.find((m) => m.id === s.modes[provider.id]) ?? provider?.modes[0];

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!provider || !mode || !prompt.trim() || busy) return;
    setBusy(true);
    setProblem("");
    try {
      await actions.start({ workspace: workspace.id, provider: provider.id, mode: mode.id, prompt });
    } catch (error) {
      setProblem(message(error));
      setBusy(false);
    }
  }

  const ask = provider ? `What should ${provider.name} work on?` : "Install a provider to start a session";
  return (
    <main className="blank">
      <form className="start" onSubmit={submit}>
        <h1>
          New session <span>in {workspace.name}</span>
        </h1>
        <div className="path">
          <Icon name="folder" />
          {workspace.path}
        </div>
        <div className="seg" role="group" aria-label="Provider">
          {s.providers.map((p) => (
            <button type="button" key={p.id} aria-pressed={p.id === provider?.id} disabled={!p.installed} title={p.installed ? undefined : p.name + " is not installed on this Mac"} onClick={() => actions.provider(p.id)}>
              <Agent provider={p.id} />
              {p.name}
            </button>
          ))}
        </div>
        <div className="composer">
          <div className="prompt">
            <b>❯</b>
            <input id="firstMessage" name="message" required maxLength={4000} autoComplete="off" autoFocus aria-label={ask} placeholder={ask} value={prompt} disabled={!provider || busy} onChange={(event) => setPrompt(event.target.value)} />
          </div>
          <div className="between">
            {provider && mode && (
              <>
                <span>
                  <Agent provider={provider.id} />
                  {provider.name}
                </span>
                <select className="modepick" aria-label={"What " + provider.name + " may do without asking"} value={mode.id} onChange={(event) => actions.mode(provider.id, event.target.value)}>
                  {provider.modes.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.label}
                    </option>
                  ))}
                </select>
              </>
            )}
            <span className="gap" />
            <button type="submit" className="solid send" aria-label="Start session" disabled={!provider || busy || !prompt.trim()}>
              <Icon name="up" width={2.2} />
            </button>
          </div>
          {problem && (
            <p className="problem" role="alert">
              {problem}
            </p>
          )}
        </div>
        <p>Opening a folder never attaches to an agent that is already running. This starts a new session you can leave and come back to.</p>
        {provider?.reports === "missing" && (
          <div className="connect">
            <p>
              {provider.name} can tell Relay when a turn starts and ends through its hooks file. Relay adds one entry to <code>{provider.hooksFile.replace(/^\/Users\/[^/]+/, "~")}</code> and leaves your other hooks as they are. Sessions work without it.
            </p>
            <button type="button" className="line" disabled={connecting} onClick={() => void connect()}>
              Add Relay's entry
            </button>
          </div>
        )}
      </form>
    </main>
  );
}
