// A workspace with no session on screen: choose a provider and say what it
// should work on.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Providers } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Dialog } from "./App";
import { combined, generalCommands, useSlash } from "./Slash";
import { accept, accepted, Warning } from "./Modes";
import type { Mode } from "./Modes";
import type { Action } from "./Slash";
import { acceptedTypes, useDraft } from "./Draft";
import { useVoice } from "./Voice";
import { useGoalTick } from "./Goal";
import type { FirstCommand } from "./state";
import { Agent, Icon } from "./icons";
import { actions, message } from "./state";
import type { State, Workspace } from "./state";
import { EffortOptions, ModelOptions, effortFor, effortsOf, modelChoices } from "./models";

export function Blank({ s, workspace, open }: { s: State; workspace: Workspace; open: (dialog: Dialog) => void }) {
  const field = useRef<HTMLTextAreaElement>(null);
  const composerRef = useRef<HTMLDivElement>(null);
  const ptt = useRef<number | null>(null);
  const pttActive = useRef(false);
  const [skills, setSkills] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [disconnecting, setDisconnecting] = useState(false);
  const [trusting, setTrusting] = useState(false);
  // An empty model or effort means the provider's default, so it is the first choice.
  const [model, setModel] = useState("");
  const [effortPick, setEffort] = useState("");
  const provider = s.providers.find((p) => p.id === s.provider && p.installed) ?? s.providers.find((p) => p.installed);
  const effort = effortFor(provider, model, effortPick);
  const missing = s.providers.filter((p) => !p.installed);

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
  // A mode in which the provider asks for nothing is picked for one session
  // at a time, after the provider's own warning. It is never remembered as
  // the mode the next session starts in.
  const [open1, setOnce] = useState<{ provider: string; mode: string }>();
  const [warning, setWarning] = useState<Mode>();
  const usual = provider?.modes.find((m) => m.id === s.modes[provider.id] && !m.open) ?? provider?.modes[0];
  const mode = (open1 && provider && open1.provider === provider.id && provider.modes.find((m) => m.id === open1.mode)) || usual;
  function chooseMode(id: string) {
    if (!provider) return;
    const wanted = provider.modes.find((m) => m.id === id);
    if (!wanted) return;
    if (!wanted.open) {
      setOnce(undefined);
      actions.mode(provider.id, id);
    } else if (accepted(provider.id, wanted)) setOnce({ provider: provider.id, mode: id });
    else setWarning(wanted);
  }

  // A session that may write gets a folder of its own unless the person says otherwise.
  // One that only reads changes nothing, so it starts in the checkout.
  const repository = s.repos[workspace.id]?.repository ?? false;
  const readOnly = mode?.id === "plan" || mode?.id === "read-only";
  const [ownChoice, setOwnChoice] = useState<boolean | null>(null);
  // Comparing gives the same task to a second model too. Each side needs a folder of its own.
  const [comparing, setComparing] = useState(false);
  const compare = repository && comparing;
  const ownFolder = compare || (repository && (ownChoice ?? !readOnly));
  const installed = s.providers.filter((p) => p.installed);
  const [rivalChoice, setRivalChoice] = useState<string>();
  const rival = installed.find((p) => p.id === rivalChoice) ?? installed.find((p) => p.id !== provider?.id) ?? provider;
  const [rivalModel, setRivalModel] = useState("");
  // The same tool on its default twice is no comparison, so its first other model is offered instead.
  const rivalPick = rival && rival.id === provider?.id && rivalModel === model ? (rival.models.find((m) => m.id !== model && !m.older)?.id ?? rivalModel) : rivalModel;
  const [rivalEffortPick, setRivalEffort] = useState("");
  const rivalEffort = effortFor(rival, rivalPick, rivalEffortPick);
  // The second model writes its own change, so it starts in a mode that edits: the one last picked for its tool when that edits,
  // else its tool's mode for accepting edits. A mode that skips the tool's checks is never picked for it.
  const [rivalModeChoice, setRivalModeChoice] = useState("");
  const writing = (rival?.modes ?? []).filter((m) => !m.open && m.id !== "plan" && m.id !== "read-only");
  const rivalMode = writing.find((m) => m.id === rivalModeChoice) ?? writing.find((m) => rival && m.id === s.modes[rival.id])
    ?? writing.find((m) => m.id === "acceptEdits" || m.id === "workspace-write" || m.id === "accept-edits") ?? writing[0];

  const tool = provider?.id;
  useEffect(() => {
    setSkills([]);
    if (!tool || !workspace.trusted) return;
    let closed = false;
    Providers.Skills(workspace.id, tool).then((names) => {
      if (!closed) setSkills(names ?? []);
    }, () => {
      if (!closed) setProblem("Could not read local skill names.");
    });
    return () => { closed = true; };
  }, [tool, workspace.id, workspace.trusted]);

  const draft = useDraft({ id: "workspace:" + workspace.id, field, container: composerRef, workspace: workspace.id, provider: tool ?? "", disabled: !workspace.trusted || !provider || busy, problem: setProblem, skills });
  const { text: prompt, attachments } = draft.current;
  const promptRef = useRef(prompt);
  promptRef.current = prompt;
  const voice = useVoice({
    disabled: !workspace.trusted || !provider || busy,
    append: (spoken) => {
      const current = promptRef.current;
      const sep = current && !/\s$/.test(current) ? " " : "";
      const next = current + sep + spoken;
      promptRef.current = next;
      draft.setText(next);
    },
    problem: setProblem,
  });
  function clearPTT() {
    if (ptt.current !== null) {
      window.clearTimeout(ptt.current);
      ptt.current = null;
    }
    if (pttActive.current) {
      pttActive.current = false;
      voice.stop();
    }
  }
  useEffect(() => () => {
    if (ptt.current !== null) {
      window.clearTimeout(ptt.current);
      ptt.current = null;
    }
    pttActive.current = false;
  }, []);

  async function start(text: string, command?: FirstCommand) {
    if (!provider || !mode || (!text.trim() && !attachments.length) || busy || draft.loading) return;
    if (!workspace.trusted) throw new Error("Trust this folder before starting a session.");
    if (compare) {
      if (command) throw new Error("A comparison starts with a message, not a command. Turn off Compare to start with /" + command.name + ".");
      if (attachments.length) throw new Error("Attachments go to one session. Remove them, or turn off Compare.");
      if (readOnly) throw new Error("Both models make a change to compare. Pick a mode in which " + provider.name + " edits files.");
      if (!rival || !rivalMode) throw new Error("Pick the second model.");
      if (rival.id === provider.id && rivalPick === model) throw new Error("Pick two different models to compare.");
      setBusy(true);
      setProblem("");
      try {
        const typed = draft.current;
        const sent = { ...typed, text: draft.whole(typed.text) };
        await actions.compare({ workspace: workspace.id, provider: provider.id, mode: mode.id, model, effort, prompt: sent.text }, { provider: rival.id, model: rivalPick, effort: rivalEffort, mode: rivalMode.id });
        draft.sent(sent, true, typed);
        setOnce(undefined);
      } catch (error) {
        setBusy(false);
        throw error;
      }
      return;
    }
    const allowed = acceptedTypes(provider.id);
    const bad = attachments.find((a) => a.mediaType && !allowed.includes(a.mediaType));
    if (bad) throw new Error(bad.name + " is not supported by " + provider.name + ".");
    setBusy(true);
    setProblem("");
    try {
      const typed = draft.current;
      const sent = { ...typed, text: draft.whole(typed.text) };
      // Started before Git has answered, the session still gets a folder of its own when this is a repository.
      const own = s.repos[workspace.id] ? ownFolder : (ownChoice ?? !readOnly) && (await actions.isRepository(workspace.id));
      const full = command ? text : sent.text;
      const rich = !command && (sent.attachments.length > 0 || new TextEncoder().encode(full).length > 4000);
      await actions.start({ workspace: workspace.id, provider: provider.id, mode: mode.id, model, effort, prompt: full.trim() || sent.attachments[0].name, ownFolder: own },
        command, rich ? { ...sent, steer: false } : undefined);
      draft.sent(sent, true, typed);
      setOnce(undefined);
    } catch (error) {
      setBusy(false);
      throw error;
    }
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    if (slash.submit()) return;
    void start(prompt).catch((error) => setProblem(message(error)));
  }

  const commands: Action[] = generalCommands(open).filter((cmd) => cmd.name !== "resume" || !provider);
  commands.push({ name: "voice", description: "Start or stop voice dictation into the message box", run: () => { voice.toggle(); } });
  if (provider?.id === "antigravity") commands.push({ name: "record", description: "Start or stop voice dictation into the message box", run: () => { voice.toggle(); } });
  if (provider) commands.push({ name: "resume", description: "Carry on an earlier " + provider.name + " conversation", run: () => open({ kind: "resume", workspace: workspace.id, provider: provider.id }) });
  if (provider && mode) {
    const modes = provider.modes.map((m) => ({ id: m.id, label: m.label }));
    commands.unshift(
      { name: "model", description: "Choose the model", current: model, choices: modelChoices(provider, true), run: setModel },
      { name: "effort", description: "Set thinking effort", current: effort, choices: [{ id: "", label: "Default effort" }, ...effortsOf(provider, model).map((id) => ({ id, label: id }))], run: setEffort },
      { name: "mode", description: "Choose the permission mode", current: mode.id, choices: modes, run: chooseMode },
      { name: "permissions", description: "Choose the permission mode", current: mode.id, choices: modes, run: chooseMode },
      { name: "commands", description: "Start a session and load all live commands", run: () => start("New session", { name: "", args: "" }) },
    );
    if (modes.some((m) => m.id === "plan")) commands.push({ name: "plan", description: "Start in plan mode", run: () => chooseMode("plan") });
  }

  const goalTick = useGoalTick({ s, provider: provider?.id ?? "", text: prompt, offered: !comparing });

  function first(name: string, args: string) {
    return start("/" + name, { name, args, check: name === "goal" && goalTick.on });
  }

  const slash = useSlash({ field, provider: provider?.name ?? "", text: prompt, setText: draft.setText, whole: draft.whole, problem: setProblem, disabled: !provider || busy,
    commands: combined(commands, initialCommands(tool, skills), first),
  });

  useLayoutEffect(() => {
    const input = field.current;
    if (!input) return;
    const box = composerRef.current;
    const keep = box ? box.offsetHeight : 0;
    const scroll = input.scrollTop;
    if (box && keep > 0) box.style.minHeight = `${keep}px`;
    input.style.height = "auto";
    input.style.height = input.scrollHeight + "px";
    if (scroll > 0) input.scrollTop = scroll;
    if (box) box.style.minHeight = "";
  }, [prompt]);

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
                setProblem("");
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
        <div ref={composerRef} className={draft.dropping ? "composer dropping" : "composer"} {...draft.dragProps}>
          <div className="prompt">
            <b>❯</b>
            <textarea ref={field} {...slash.input} {...draft.input}
              onBlur={() => { slash.input.onBlur(); draft.blur(); clearPTT(); }}
              onKeyDown={(event) => {
                if (slash.key(event) || draft.key(event)) return;
                const bare = !event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey;
                if (provider?.id === "claude" && event.altKey && !event.metaKey && !event.ctrlKey && event.code === "KeyP" && slash.openPicker("model")) {
                  event.preventDefault();
                  return;
                }
                if (provider?.id === "codex" && event.key === "F8" && bare) {
                  event.preventDefault();
                  voice.toggle();
                  return;
                }
                if (provider?.id === "antigravity" && event.key === "F5" && bare) {
                  event.preventDefault();
                  voice.toggle();
                  return;
                }
                if (provider?.id === "claude" && event.key === " " && bare && (pttActive.current || (ptt.current !== null && event.repeat))) {
                  event.preventDefault();
                  return;
                }
                if (provider?.id === "claude" && event.key === " " && bare && !prompt && !attachments.length && !event.repeat && !voice.listening) {
                  ptt.current = window.setTimeout(() => {
                    ptt.current = null;
                    pttActive.current = true;
                    if ((field.current?.value ?? "").trim() === "") draft.setText("");
                    voice.start();
                  }, 450);
                }
                if (event.key === "Enter" && !event.shiftKey && !event.altKey) {
                  event.preventDefault();
                  event.currentTarget.form?.requestSubmit();
                }
              }}
              onKeyUp={(event) => {
                if (event.key !== " ") return;
                clearPTT();
              }}
              id="firstMessage" className="field" name="message" rows={1}
              autoComplete="off" autoFocus aria-label={ask} placeholder={ask} value={prompt} disabled={!provider || busy} />
          </div>
          {warning && provider ? (
            <Warning mode={warning} onCancel={() => { setWarning(undefined); field.current?.focus(); }}
              onAccept={() => { accept(provider.id, warning); setOnce({ provider: provider.id, mode: warning.id }); setWarning(undefined); field.current?.focus(); }} />
          ) : (slash.picking && slash.menu) || draft.menu || slash.menu}
          {draft.chips}
          <div className="between">
            {provider && mode && (
              <>
                <span>
                  <Agent provider={provider.id} />
                  {provider.name}
                </span>
                <select className={"modepick" + (mode.open ? " open" : "")} aria-label={"What " + provider.name + " may do without asking"} value={mode.id} title={mode.description} onChange={(event) => chooseMode(event.target.value)}>
                  {provider.modes.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.label}
                    </option>
                  ))}
                </select>
                {provider.models.length > 0 && (
                  <select className="modepick" aria-label={"Model for " + provider.name} value={model} disabled={busy} onChange={(event) => setModel(event.target.value)}>
                    <ModelOptions provider={provider} />
                  </select>
                )}
                {effortsOf(provider, model).length > 0 && (
                  <select className="modepick" aria-label={"Effort for " + provider.name} value={effort} disabled={busy} onChange={(event) => setEffort(event.target.value)}>
                    <EffortOptions provider={provider} model={model} />
                  </select>
                )}
              </>
            )}
            <div className="right">
              {voice.listening && <span className="around voiceon" role="status">{voice.interim ? "Listening: " + voice.interim : "Listening…"}</span>}
              <button type="button" className={voice.listening ? "mini voiceon" : "mini"} title={voice.listening ? "Stop voice dictation" : "Voice dictation (/voice)"} aria-label={voice.listening ? "Stop voice dictation" : "Voice dictation"} aria-pressed={voice.listening} disabled={!provider || busy || !workspace.trusted} onClick={voice.toggle}>
                <Icon name="mic" />
              </button>
              {draft.picker}
              <button type="submit" className="solid send" aria-label="Start session" disabled={!provider || busy || !workspace.trusted || draft.loading || (!prompt.trim() && !attachments.length)}>
                <Icon name="up" width={2.2} />
              </button>
            </div>
          </div>
          {slash.hint && <small className="argument">{slash.hint}</small>}
          {goalTick.box}
          {problem && (
            <p className="problem" role="alert">
              {problem}
            </p>
          )}
        </div>
        {repository && (
          <label className="ownfolder">
            <input type="checkbox" checked={ownFolder} disabled={busy || compare} onChange={(event) => setOwnChoice(event.target.checked)} />
            <span>
              Work in its own folder
              <small>{compare ? "Each model works in a folder of its own, so the two changes stay apart." : ownFolder ? "Starts from the latest main on a branch of its own, keeping this session’s edits apart from your checkout and other sessions." : "Edits land in your checkout, alongside anything already there."}</small>
            </span>
          </label>
        )}
        {repository && (
          <label className="ownfolder">
            <input type="checkbox" checked={comparing} disabled={busy || installed.length === 0} onChange={(event) => setComparing(event.target.checked)} />
            <span>
              Compare with another model
              <small>Gives this task to a second model as well, each in a folder of its own from the same commit of main. Once both finish, a model that wrote neither reviews them, and you keep one.</small>
            </span>
          </label>
        )}
        {compare && rival && (
          <div className="rival" role="group" aria-label="Second model">
            <span>Against</span>
            <select className="modepick" aria-label="Second tool" value={rival.id} disabled={busy} onChange={(event) => { setRivalChoice(event.target.value); setRivalModel(""); setRivalEffort(""); setRivalModeChoice(""); }}>
              {installed.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
            {rival.models.length > 0 && (
              <select className="modepick" aria-label={"Model for " + rival.name} value={rivalPick} disabled={busy} onChange={(event) => setRivalModel(event.target.value)}>
                <ModelOptions provider={rival} />
              </select>
            )}
            {effortsOf(rival, rivalPick).length > 0 && (
              <select className="modepick" aria-label={"Effort for " + rival.name} value={rivalEffort} disabled={busy} onChange={(event) => setRivalEffort(event.target.value)}>
                <EffortOptions provider={rival} model={rivalPick} />
              </select>
            )}
            {rivalMode && (
              <select className="modepick" aria-label={"What " + rival.name + " may do without asking"} value={rivalMode.id} title={rivalMode.description} disabled={busy} onChange={(event) => setRivalModeChoice(event.target.value)}>
                {writing.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.label}
                  </option>
                ))}
              </select>
            )}
          </div>
        )}
        <p>Opening a folder never attaches to an agent that is already running. This starts a new session you can leave and come back to.</p>
        {provider?.hooked && (
          <div className="connect">
            <p>An earlier version of Relay added a hook to Antigravity's settings. It is no longer needed.</p>
            <button type="button" className="line" disabled={disconnecting} onClick={() => void disconnect()}>
              Disconnect
            </button>
          </div>
        )}
      </form>
    </main>
  );
}

// These controls can start a session. The live menu is authoritative once
// the provider has loaded workspace settings, plugins and account features.
function initialCommands(provider: string | undefined, skills: string[]) {
  const list = [{ name: "status", description: "Show session status", argument: "" }];
  if (provider === "codex") {
    list.push({ name: "plan", description: "Enter plan mode", argument: "[task]" },
      { name: "skills", description: "List available skills", argument: "" });
  }
  if (provider === "claude" || provider === "codex") {
    list.push({ name: "review", description: "Start a code review", argument: "[instructions]" });
  }
  list.push({ name: "goal", description: "Set a goal", argument: "goal" });
  for (const name of skills) list.push({ name, description: "Local skill", argument: "[arguments]" });
  return list;
}
