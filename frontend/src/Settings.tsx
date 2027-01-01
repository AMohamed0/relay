import { useEffect, useRef, useState } from "react";
import { Browser } from "@wailsio/runtime";
import { Appearance, Settings } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { LookSettings } from "./Appearance";
import { Modal } from "./dialogs";
import { actions, message, useRelay } from "./state";
import type { State } from "./state";

type Config = Awaited<ReturnType<typeof Settings.Get>>;

const MACOS_SOUNDS = [
  "Funk", "Glass", "Pop", "Ping", "Tink", "Bottle", "Purr",
  "Hero", "Submarine", "Morse", "Blow", "Frog", "Sosumi", "Basso",
];

function soundLabel(id: string): string {
  if (id === "none") return "Silent";
  if (id.startsWith("macos:")) return id.slice(6);
  if (id.startsWith("custom:")) return id.slice(7);
  return id;
}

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

export function SettingsDialog({ close: closed }: { close: () => void }) {
  const s = useRelay();
  // The look changes as it is tried. Closing without Save puts back the one from before.
  const before = useRef({ theme: s.theme, themes: s.themes, wallpaper: s.wallpaper, own: s.own, show: s.show, cards: s.cards });
  const kept = useRef(false);
  function close() {
    if (!kept.current) actions.look(before.current);
    void Appearance.KeepWallpaper((kept.current ? s.own : before.current.own)?.file ?? "").catch(() => undefined);
    closed();
  }
  const [config, setConfig] = useState<Config>();
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const [version, setVersion] = useState("");
  const [helper, setHelper] = useState<{ ok: boolean; text: string } | null>(null);
  const [checkingHelper, setCheckingHelper] = useState(false);
  const [customSounds, setCustomSounds] = useState<string[]>([]);
  const [soundStatus, setSoundStatus] = useState<{ ok: boolean; text: string } | null>(null);
  const { update, workspaces } = s;
  // setups holds each workspace's setup command as edited here, by workspace ID.
  const [setups, setSetups] = useState<Record<string, string>>(() => Object.fromEntries(workspaces.map((w) => [w.id, w.setup])));
  useEffect(() => {
    void Settings.Get().then(setConfig, (error) => setProblem(message(error)));
    void Settings.Version().then(setVersion, () => setVersion(""));
    void Settings.CustomSounds().then(setCustomSounds, () => setCustomSounds([]));
  }, []);

  async function testSound(id: string) {
    if (!config) return;
    setSoundStatus(null);
    if (id === "none") {
      setSoundStatus({ ok: true, text: "Silent (no sound)." });
      return;
    }
    try {
      await Settings.PlaySound(id, config.soundVol || 75);
    } catch (error) {
      setSoundStatus({ ok: false, text: message(error) });
    }
  }

  async function pickSound(which: "soundInput" | "soundDone") {
    if (!config) return;
    setSoundStatus(null);
    try {
      const chosen = await Settings.ChooseSound();
      if (!chosen) return;
      setConfig({ ...config, [which]: chosen });
      setCustomSounds((prev) => (prev.includes(chosen) ? prev : [...prev, chosen].sort()));
      setSoundStatus({ ok: true, text: `Imported “${soundLabel(chosen)}”.` });
      void Settings.PlaySound(chosen, config.soundVol || 75).catch(() => undefined);
    } catch (error) {
      setSoundStatus({ ok: false, text: message(error) });
    }
  }

  function soundChoices(selected: string) {
    const imported = [...customSounds];
    if (selected.startsWith("custom:") && !imported.includes(selected)) imported.push(selected);
    return (
      <>
        <option value="none">Silent</option>
        <optgroup label="macOS sounds">
          {MACOS_SOUNDS.map((name) => (
            <option key={name} value={"macos:" + name}>
              {name}
            </option>
          ))}
        </optgroup>
        {imported.length > 0 && (
          <optgroup label="Custom audio clips">
            {imported.map((id) => (
              <option key={id} value={id}>
                {soundLabel(id)}
              </option>
            ))}
          </optgroup>
        )}
      </>
    );
  }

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
      for (const one of workspaces) {
        const command = (setups[one.id] ?? "").trim();
        if (command !== one.setup) await actions.setSetup(one.id, command);
      }
      window.dispatchEvent(new Event("relay:settings-changed"));
      kept.current = true;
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
          <LookSettings s={s} />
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
            <h3>Voice dictation</h3>
            <label>
              Who listens
              <select value={config.dictation} onChange={(e) => setConfig({ ...config, dictation: e.target.value })}>
                <option value="claude">Claude Code</option>
                <option value="apple">Apple</option>
              </select>
            </label>
            <small>
              {config.dictation === "apple"
                ? "macOS turns your speech into text, and may send the sound to Apple."
                : "Your own Claude Code sends the sound to Anthropic and knows coding words. It uses no tokens. Relay uses Apple when Claude Code can't listen."}
            </small>
          </section>
          <section>
            <h3>Notification sounds</h3>
            <small>Play a sound when a session needs input or finishes. Pick a macOS sound or import your own MP3, M4A, WAV, or AIFF clip.</small>
            <label>
              Play sounds
              <select value={config.soundMode} onChange={(e) => setConfig({ ...config, soundMode: e.target.value })}>
                <option value="background-or-inactive">Unfocused window or inactive session</option>
                <option value="background">Only when Relay is unfocused</option>
                <option value="always">Always</option>
                <option value="off">Off</option>
              </select>
            </label>
            <label>
              Volume
              <select value={String(config.soundVol || 75)} onChange={(e) => setConfig({ ...config, soundVol: Number(e.target.value) })}>
                <option value="25">25%</option>
                <option value="50">50%</option>
                <option value="75">75%</option>
                <option value="100">100%</option>
              </select>
            </label>
            <label>
              Needs input / approval
              <select value={config.soundInput} onChange={(e) => setConfig({ ...config, soundInput: e.target.value })}>
                {soundChoices(config.soundInput)}
              </select>
            </label>
            <div className="flex" style={{ marginTop: 8 }}>
              <button type="button" className="line" onClick={() => void testSound(config.soundInput)}>Test</button>
              <button type="button" className="line" onClick={() => void pickSound("soundInput")}>Choose audio file…</button>
            </div>
            <label>
              Task done
              <select value={config.soundDone} onChange={(e) => setConfig({ ...config, soundDone: e.target.value })}>
                {soundChoices(config.soundDone)}
              </select>
            </label>
            <div className="flex" style={{ marginTop: 8 }}>
              <button type="button" className="line" onClick={() => void testSound(config.soundDone)}>Test</button>
              <button type="button" className="line" onClick={() => void pickSound("soundDone")}>Choose audio file…</button>
            </div>
            {soundStatus?.ok && <small role="status" style={{ display: "block", marginTop: 8 }}>{soundStatus.text}</small>}
            {soundStatus && !soundStatus.ok && <p className="problem" role="alert">{soundStatus.text}</p>}
          </section>
          {workspaces.length > 0 && (
            <section>
              <h3>New session folders</h3>
              <small>Runs once in each new session folder before the agent starts, for example npm ci. Leave empty to skip.</small>
              {workspaces.map((one) => (
                <label key={one.id}>
                  {one.name}
                  <input
                    type="text"
                    className="code"
                    spellCheck={false}
                    autoCorrect="off"
                    autoCapitalize="off"
                    placeholder="No setup command"
                    maxLength={1000}
                    value={setups[one.id] ?? ""}
                    onChange={(e) => setSetups({ ...setups, [one.id]: e.target.value })}
                  />
                </label>
              ))}
            </section>
          )}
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
