import { useEffect, useState } from "react";
import { Browser } from "@wailsio/runtime";
import { Settings } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Modal } from "./dialogs";
import { actions, message, useRelay } from "./state";
import type { State } from "./state";

type Config = Awaited<ReturnType<typeof Settings.Get>>;
const variables: Record<string, string> = {
  anthropic: "ANTHROPIC_API_KEY",
  openai: "OPENAI_API_KEY",
  gemini: "GEMINI_API_KEY",
  github: "GH_TOKEN or GITHUB_TOKEN",
};

// A native secure field keeps keys out of JavaScript and debug logs.
function Credential({ account, env, choose }: { account: string; env: boolean; choose: (enabled: boolean) => void }) {
  const [saved, setSaved] = useState<boolean | null>(null);
  const [status, setStatus] = useState("");
  const [busy, setBusy] = useState(false);
  const noun = account === "github" ? "token" : "key";

  // readKeys asks Keychain whether a value is stored, so the line below the field stays true.
  function readKeys() {
    Settings.KeyStatus().then(
      (keys) => setSaved(keys[account] ?? false),
      () => setSaved(null),
    );
  }
  useEffect(() => {
    if (!env) readKeys();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [env]);

  async function edit(remove: boolean) {
    setBusy(true);
    setStatus("");
    try {
      if (await Settings.EditKey(account, remove)) {
        setStatus(remove ? "Removed from Keychain." : "Saved in Keychain.");
        if (account === "github") window.dispatchEvent(new Event("relay:settings-changed"));
      }
      readKeys();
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
      {env ? (
        <small>Relay reads the variable from the environment it was opened with. Keychain is not used.</small>
      ) : (
        <>
          <div className="flex">
            <span role="status">{saved === null ? "" : saved ? "Saved in Keychain" : account === "github" ? "No token saved" : "No key saved"}</span>
            <button type="button" className="line" disabled={busy} onClick={() => void edit(false)}>
              Set {noun} in Keychain
            </button>
            <button type="button" className="deny" disabled={busy || saved === false} onClick={() => void edit(true)}>
              Remove
            </button>
            <small role="status">{status}</small>
          </div>
          <small>macOS may ask once for permission before Relay uses the Keychain.</small>
        </>
      )}
    </div>
  );
}

// UpdateNote says whether a newer Relay exists, with a way to its release page.
function UpdateNote({ update }: { update: State["update"] }) {
  const [failed, setFailed] = useState("");
  if (update.problem) return <p className="problem" role="alert">{update.problem}</p>;
  if (!update.result) return null;
  const { current, latest, newer, url } = update.result;
  return (
    <>
      <p role="status" className="update" style={{ margin: "10px 0 0", fontSize: 13 }}>
        {newer ? `Relay ${latest} is available.` : `Relay ${current} is current.`}
        {newer && (
          <button type="button" className="line" onClick={() => void Browser.OpenURL(url).then(() => setFailed(""), () => setFailed("Could not open the release page."))}>
            Open release page
          </button>
        )}
      </p>
      {failed && <p className="problem" role="alert">{failed}</p>}
    </>
  );
}

export function AboutDialog({ close }: { close: () => void }) {
  const { update } = useRelay();
  const [version, setVersion] = useState("");
  useEffect(() => {
    void Settings.Version().then(setVersion, () => setVersion(""));
  }, []);
  return (
    <Modal title="About Relay" close={close}>
      <p>Relay {version}</p>
      <UpdateNote update={update} />
      <div className="buttons">
        <button type="button" className="line" disabled={update.checking} onClick={() => void actions.checkUpdates()}>
          {update.checking ? "Checking…" : "Check for updates"}
        </button>
        <button type="button" className="solid" onClick={close}>
          Done
        </button>
      </div>
    </Modal>
  );
}

export function SettingsDialog({ close }: { close: () => void }) {
  const [config, setConfig] = useState<Config>();
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const [version, setVersion] = useState("");
  const [helper, setHelper] = useState<{ ok: boolean; text: string } | null>(null);
  const [checkingHelper, setCheckingHelper] = useState(false);
  const { update } = useRelay();
  useEffect(() => {
    void Settings.Get().then(setConfig, (error) => setProblem(message(error)));
    void Settings.Version().then(setVersion, () => setVersion(""));
  }, []);

  // checkHelper runs the helper once, so a helper that cannot run says why instead of failing quietly.
  // It checks what the dialog shows now, before anything is saved.
  async function checkHelper() {
    if (!config) return;
    setCheckingHelper(true);
    setHelper(null);
    try {
      const title = await Settings.CheckHelper(config);
      setHelper({ ok: true, text: `Helper works. Sample title: “${title}”.` });
    } catch (error) {
      setHelper({ ok: false, text: message(error) });
    }
    setCheckingHelper(false);
  }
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
            <div className="flex" style={{ marginTop: 12 }}>
              <button type="button" className="line" disabled={checkingHelper} onClick={() => void checkHelper()}>
                {checkingHelper ? "Checking…" : "Check helper"}
              </button>
              {helper?.ok && <small role="status">{helper.text}</small>}
            </div>
            {helper && !helper.ok && (
              <p className="problem" role="alert">
                {helper.text}
              </p>
            )}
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
      <UpdateNote update={update} />
      <div className="buttons">
        {version && <small className="version">Relay {version}</small>}
        <button type="button" className="line" disabled={update.checking} onClick={() => void actions.checkUpdates()}>
          {update.checking ? "Checking…" : "Check for updates"}
        </button>
        <button type="button" onClick={close}>Cancel</button>
        <button type="button" className="solid" disabled={busy || !config} onClick={() => void save()}>Save settings</button>
      </div>
    </Modal>
  );
}
