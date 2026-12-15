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
  const [disconnecting, setDisconnecting] = useState(false);
  const [trusting, setTrusting] = useState(false);
  // An empty model or effort means the provider's default, so it is the first choice.
  const [model, setModel] = useState("");
  const [effort, setEffort] = useState("");
  const provider = s.providers.find((p) => p.id === s.provider && p.installed) ?? s.providers.find((p) => p.installed);
  const missing = s.providers.filter((p) => !p.installed);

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

  async function disconnect() {
    setDisconnecting(true);
    setProblem("");
    try {
      await actions.disconnectAntigravity();
    } catch (error) {
      setProblem(message(error));
    }
    setDisconnecting(false);
  }

  async function trust() {
    setTrusting(true);
    setProblem("");
    try {
      await actions.trustWorkspace(workspace.id);
    } catch (error) {
      setProblem(message(error));
    }
    setTrusting(false);
  }
  const mode = provider?.modes.find((m) => m.id === s.modes[provider.id]) ?? provider?.modes[0];
  const hooks = provider?.hooksFile.replace(/^\/Users\/[^/]+/, "~");

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!provider || !mode || !prompt.trim() || busy || !workspace.trusted) return;
    setBusy(true);
    setProblem("");
    try {
      await actions.start({ workspace: workspace.id, provider: provider.id, mode: mode.id, model, effort, prompt });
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
            <button
              type="button"
              key={p.id}
              aria-pressed={p.id === provider?.id}
              disabled={!p.installed}
              onClick={() => {
                actions.provider(p.id);
                setModel("");
                setEffort("");
              }}
            >
              <Agent provider={p.id} />
              {p.name}
            </button>
          ))}
        </div>
        {missing.map((p) => (
          <p key={p.id}>
            {p.name} is not installed on this Mac. Install {p.name}, then reopen Relay.
          </p>
        ))}
        {!workspace.trusted && (
          <div className="callout approval" role="group" aria-label="Trust this folder">
            <h4>Not trusted yet</h4>
            <p>Sessions here can run this folder's own hooks and tools without asking again. Start one only in a folder you trust.</p>
            <div className="buttons">
              <button type="button" className="solid" disabled={trusting} onClick={() => void trust()}>
                Trust this folder
              </button>
            </div>
          </div>
        )}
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
                {provider.models.length > 0 && (
                  <select className="modepick" aria-label={"Model for " + provider.name} value={model} disabled={busy} onChange={(event) => setModel(event.target.value)}>
                    <option value="">Default model</option>
                    {provider.models.map((m) => (
                      <option key={m.id} value={m.id}>
                        {m.name}
                      </option>
                    ))}
                  </select>
                )}
                {provider.efforts.length > 0 && (
                  <select className="modepick" aria-label={"Effort for " + provider.name} value={effort} disabled={busy} onChange={(event) => setEffort(event.target.value)}>
                    <option value="">Default effort</option>
                    {provider.efforts.map((e) => (
                      <option key={e} value={e}>
                        {e}
                      </option>
                    ))}
                  </select>
                )}
              </>
            )}
            <span className="gap" />
            <button type="submit" className="solid send" aria-label="Start session" disabled={!provider || busy || !workspace.trusted || !prompt.trim()}>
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
              {provider.name} can tell Relay when a turn starts and ends through its hooks file. Relay adds one entry to <code>{hooks}</code> and leaves your other hooks as they are. Sessions work without it.
            </p>
            <button type="button" className="line" disabled={connecting || disconnecting} onClick={() => void connect()}>
              Add Relay's entry
            </button>
          </div>
        )}
        {provider?.id === "antigravity" && provider.reports === "ready" && (
          <div className="connect">
            <p>
              Relay's entry is in <code>{hooks}</code>. Removing it leaves your other hooks as they are. Sessions still work, but Relay stops seeing when their turns start and end.
            </p>
            <button type="button" className="line" disabled={connecting || disconnecting} onClick={() => void disconnect()}>
              Remove Relay's entry
            </button>
          </div>
        )}
      </form>
    </main>
  );
}
