import { useEffect, useState } from "react";
import { Settings } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Modal } from "./dialogs";
import { message } from "./state";

type Config = Awaited<ReturnType<typeof Settings.Get>>;
const variables: Record<string, string> = {
  anthropic: "ANTHROPIC_API_KEY",
  openai: "OPENAI_API_KEY",
  gemini: "GEMINI_API_KEY",
  github: "GH_TOKEN or GITHUB_TOKEN",
};

// A native secure field keeps keys out of JavaScript and debug logs.
function Credential({ account, env, choose }: { account: string; env: boolean; choose: (enabled: boolean) => void }) {
  const [status, setStatus] = useState("");
  const [busy, setBusy] = useState(false);
  async function edit(remove: boolean) {
    setBusy(true);
    setStatus("");
    try {
      if (await Settings.EditKey(account, remove)) {
        setStatus(remove ? "Removed from Keychain." : "Saved in Keychain.");
        if (account === "github") window.dispatchEvent(new Event("relay:settings-changed"));
      }
    } catch (error) {
      setStatus(message(error));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="credential">
      <label className="accept">
        <input type="checkbox" checked={env} onChange={(e) => choose(e.target.checked)} />
        Use {variables[account]} from Relay’s environment
      </label>
      {!env && (
        <div className="flex">
          <button type="button" className="line" disabled={busy} onClick={() => void edit(false)}>Set {account === "github" ? "token" : "key"} in Keychain</button>
          <button type="button" className="deny" disabled={busy} onClick={() => void edit(true)}>Remove</button>
          <small role="status">{status}</small>
        </div>
      )}
    </div>
  );
}

export function SettingsDialog({ close }: { close: () => void }) {
  const [config, setConfig] = useState<Config>();
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const [version, setVersion] = useState("");
  useEffect(() => {
    void Settings.Get().then(setConfig, (error) => setProblem(message(error)));
    void Settings.Version().then(setVersion, () => setVersion(""));
  }, []);
  async function save() {
    if (!config || busy) return;
    setBusy(true);
    try {
      await Settings.Save(config);
      window.dispatchEvent(new Event("relay:settings-changed"));
      close();
    } catch (error) {
      setProblem(message(error));
      setBusy(false);
    }
  }
  return (
    <Modal title="Settings" close={close}>
      {config && (
        <div className="preferences">
          <section>
            <h3>Session helpers</h3>
            <small>Each call uses your subscription or API credits.</small>
            <label className="accept">
              <input type="checkbox" checked={config.autoTitle} onChange={(e) => setConfig({ ...config, autoTitle: e.target.checked })} />
              <span>Auto-title sessions<small>Send the opening message for a short title.</small></span>
            </label>
            <label className="accept">
              <input type="checkbox" checked={config.smartSummary} onChange={(e) => setConfig({ ...config, smartSummary: e.target.checked })} />
              <span>Smart checkpoint summaries<small>Send the objective and tracked changes for a draft you review when Relay assembles a handoff.</small></span>
            </label>
            <label>
              Helper provider
              <select value={config.provider} onChange={(e) => setConfig({ ...config, provider: e.target.value, useEnv: false })}>
                <optgroup label="Subscription CLI">
                  <option value="claude">Claude Code · subscription</option>
                  <option value="codex">Codex · subscription</option>
                </optgroup>
                <optgroup label="Direct API key">
                  <option value="anthropic">Anthropic · API</option>
                  <option value="openai">OpenAI · API</option>
                  <option value="gemini">Gemini · API</option>
                </optgroup>
              </select>
            </label>
            {variables[config.provider] && <Credential key={config.provider} account={config.provider} env={config.useEnv} choose={(useEnv) => setConfig({ ...config, useEnv })} />}
          </section>
          <section>
            <h3>GitHub</h3>
            <small>Check the active branch for a pull request and CI results.</small>
            <label>
              Inspector access
              <select value={config.githubMode} onChange={(e) => setConfig({ ...config, githubMode: e.target.value, githubEnv: false })}>
                <option value="gh">GitHub CLI · signed-in account</option>
                <option value="api">GitHub API · personal access token</option>
                <option value="off">Off</option>
              </select>
            </label>
            {config.githubMode === "api" && <Credential account="github" env={config.githubEnv} choose={(githubEnv) => setConfig({ ...config, githubEnv })} />}
          </section>
        </div>
      )}
      {problem && <p className="problem" role="alert">{problem}</p>}
      <div className="buttons">
        {version && <small className="version">Relay {version}</small>}
        <button type="button" onClick={close}>Cancel</button>
        <button type="button" className="solid" disabled={busy || !config} onClick={() => void save()}>Save settings</button>
      </div>
    </Modal>
  );
}
