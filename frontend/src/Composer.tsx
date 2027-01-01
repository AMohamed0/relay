// The message box at the foot of a session. It sends text to the provider,
// and a line that starts with "/" can open a Relay command instead.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent } from "react";
import { Chats } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Agent, Icon } from "./icons";
import { GoalPending, useGoalTick } from "./Goal";
import { actions, firstCommands, message } from "./state";
import type { Session, State, Unsent } from "./state";
import { providerName } from "./App";
import type { Dialog } from "./App";
import { useDraft } from "./Draft";
import { useAround, useCommands, useDoing } from "./conversation";
import type { Conversation } from "./conversation";
import { combined, generalCommands, useSlash } from "./Slash";
import type { Action } from "./Slash";
import { CommandPanel } from "./Panel";
import { useModes } from "./Modes";
import { useRewind } from "./Rewind";
import { ContextMeter } from "./Context";
import { useVoice } from "./Voice";
import { modelChoices } from "./models";

// hold says why a message cannot be sent right now, or nothing when it can. A provider that is
// working takes a message and keeps it for its next turn, and one that waits for an answer takes
// a message too: a message is never an answer.
function hold(session: Session): string {
  if (session.legacy) return "Resume in Relay chat to send messages";
  if (!session.live) return "Not running";
  if (session.parked) return "Parked: its work was handed to another session";
  return "";
}

// The keys of the message box, as the shortcut list of each provider's own
// terminal names them. Only keys that work in Relay are listed.
const shortcuts: Record<string, [string, string][]> = {
  claude: [
    ["/", "commands"], ["@", "file paths"], ["!", "shell command"], ["shift + tab", "cycle permission modes"],
    ["option + p", "choose the model"], ["option + t", "toggle extended thinking"], ["option + o", "toggle Fast mode"], ["ctrl + b, ctrl + x ctrl + b", "move active tasks to the background"], ["ctrl + x ctrl + k (x2)", "stop all background tasks"],
    ["esc", "stop the turn"], ["esc esc", "clear the draft"], ["ctrl + c", "stop the turn, or clear the draft"],
    ["shift + enter", "new line"], ["option + enter", "new line"], ["ctrl + j", "new line"], ["\\ enter", "new line"],
    ["up, down", "earlier prompts"], ["ctrl + r", "search earlier prompts"], ["ctrl + s", "stash the draft"],
    ["ctrl + u", "delete to the start of the line"], ["ctrl + w", "delete the word before"], ["hold space", "voice dictation"],
  ],
  codex: [
    ["/", "commands"], ["@", "file paths"], ["$", "skills"], ["!", "shell command"], ["shift + tab", "plan mode"],
    ["enter", "send, or steer the running turn"], ["tab", "queue behind the running turn"],
    ["esc", "interrupt"], ["ctrl + c", "interrupt, or clear the draft"],
    ["shift + enter", "new line"], ["alt + enter", "new line"], ["ctrl + j", "new line"],
    ["up, down", "earlier prompts"], ["ctrl + r", "search earlier prompts"],
    ["alt + ,", "less reasoning effort"], ["alt + .", "more reasoning effort"], ["f2", "warnings"], ["f8", "toggle voice dictation"],
    ["ctrl + /", "side conversation"], ["alt + left, alt + right", "switch subagent view"],
  ],
  antigravity: [
    ["/", "commands"], ["@", "file paths"], ["!", "shell command"], ["shift + tab", "cycle modes"],
    ["enter", "send"], ["alt + m", "send now or steer the running turn"],
    ["esc", "interrupt"], ["esc esc", "clear the prompt"], ["ctrl + c", "interrupt, or clear the prompt"],
    ["shift + enter", "new line"], ["alt + enter", "new line"], ["ctrl + j", "new line"], ["\\ enter", "new line"],
    ["up, down", "earlier prompts"], ["alt + up", "take back the last queued message"], ["f5, /voice, /record", "voice dictation"],
  ],
};

function Shortcuts({ provider }: { provider: string }) {
  return (
    <div className="slash keys" role="note" aria-label="Keyboard shortcuts">
      <dl>
        {(shortcuts[provider] ?? []).map(([key, does]) => (
          <div key={key}>
            <dt>{key}</dt>
            <dd>{does}</dd>
          </div>
        ))}
      </dl>
    </div>
  );
}

// view is the open conversation the message goes through. It is empty for the moment it takes to open.
export function Composer({ conversation, s, session, view, focused, open, onSent, onResize }: { conversation: Conversation; s: State; session: Session; view: string; focused: boolean; open: (dialog: Dialog) => void; onSent: () => void; onResize?: () => void }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [keys, setKeys] = useState(false);
  // escaped is when Esc was last pressed over a draft: a second press soon after clears it.
  const escaped = useRef(0);
  // chord tracks Ctrl+X prefixes and killChord tracks double Ctrl+X Ctrl+K to stop all background tasks.
  const chord = useRef(0);
  const killChord = useRef(0);
  // ptt tracks push-to-talk Space hold on an empty Claude Code box.
  const ptt = useRef<number | null>(null);
  const pttActive = useRef(false);
  const caret = useRef<number | null>(null);
  const field = useRef<HTMLTextAreaElement>(null);
  const composerRef = useRef<HTMLFormElement>(null);
  const name = providerName(s, session.provider);
  const held = hold(session);
  const workspace = s.workspaces.find((w) => w.id === session.workspace);
  const branch = session.branch || s.repos[session.workspace]?.branch;

  const remote = useCommands(conversation);
  const doing = useDoing(conversation);
  const around = useAround(conversation);
  const draft = useDraft({ id: "session:" + session.id, field, container: composerRef, workspace: session.workspace, session: session.id, provider: session.provider, disabled: !!held || busy || !view, problem: setProblem,
    agents: around?.agents,
    skills: useMemo(() => remote.filter((cmd) => cmd.category === "skill").map((cmd) => cmd.name), [remote]),
  });
  const { text, attachments } = draft.current;
  const setText = draft.setText;
  const textRef = useRef(text);
  textRef.current = text;
  const attachmentsRef = useRef(attachments);
  attachmentsRef.current = attachments;
  const voice = useVoice({
    disabled: !!held || busy || !view,
    append: (spoken) => {
      const current = textRef.current;
      const sep = current && !/\s$/.test(current) ? " " : "";
      const next = current + sep + spoken;
      textRef.current = next;
      setText(next);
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
  const provider = s.providers.find((p) => p.id === session.provider);
  const controls = remote.map((cmd) => {
    if (cmd.choices?.length || cmd.name !== "model") return cmd;
    return { ...cmd, choices: provider ? modelChoices(provider, false) : undefined };
  });
  const local: Action[] = [
    { name: "new", description: "Start a session in this workspace", run: actions.newSession },
    { name: "clear", description: "Start fresh and keep this session", run: actions.newSession },
    { name: "find", description: "Find text in this session", run: () => { window.dispatchEvent(new Event("relay:find")); } },
    { name: "inspector", description: "Show or hide the inspector", run: () => actions.inspector() },
    { name: "diff", description: "Show changed files in the inspector", run: () => actions.inspector(true) },
    { name: "rename", description: "Rename this session", argument: "[title]", run: (title) => title ? actions.rename(session.id, title) : open({ kind: "rename", session }) },
    { name: "handoff", description: "Hand this work to another session", run: () => open({ kind: "handoff", session }) },
    { name: "checkpoint", description: "Save a checkpoint of this session", run: () => open({ kind: "checkpoint", session }) },
    { name: "delegate", description: "Delegate a task", run: () => open({ kind: "delegate", session }) },
    { name: "history", description: "Show session checkpoints", run: () => open({ kind: "history", session }) },
    { name: "copy", description: "Copy the last reply", run: async () => {
      const last = conversation.all().reverse().find((item) => item.kind === "text" && !item.parent);
      if (!last) throw new Error("There is no reply to copy yet.");
      await navigator.clipboard.writeText(last.text);
    } },
    { name: "end", description: "End this session", run: () => open({ kind: "end", session }) },
    ...(around?.rewind?.length ? [{ name: "rewind", description: "Go back to before one of your messages", run: () => { rewind.open(); } }, { name: "undo", description: "Go back to before one of your messages", run: () => { rewind.open(); } }] : []),
    { name: "fork", description: "Carry this conversation on as a copy, in a new session", run: () => actions.fork(session.id) },
    ...(session.provider === "codex" ? [] : [{ name: "branch", description: "Carry this conversation on as a copy, in a new session", run: () => actions.fork(session.id) }]),
    { name: "resume", description: "Carry on an earlier " + name + " conversation", run: () => open({ kind: "resume", workspace: session.workspace, provider: session.provider }) },
    { name: "voice", description: "Start or stop voice dictation into the message box", run: () => { voice.toggle(); } },
    ...(session.provider === "antigravity" ? [{ name: "record", description: "Start or stop voice dictation into the message box", run: () => { voice.toggle(); } }] : []),
    ...generalCommands(open).filter((cmd) => cmd.name !== "resume" && (cmd.name !== "usage" || !remote.some((c) => c.name === "usage"))),
  ];
  if (session.provider === "claude") local.push({ name: "reset", description: "Start fresh and keep this session", run: actions.newSession });
  if (session.status === "working") local.push({ name: session.provider === "codex" ? "interrupt" : "stop", description: "Stop the current turn", run: () => Chats.Stop(view) });
  if (session.provider === "codex") {
    for (const alias of ["quit", "exit"]) local.push({ name: alias, description: "Review ending this session", run: () => open({ kind: "end", session }) });
  }

  const mode = useModes({ conversation, view, provider: session.provider, providerName: name, field, disabled: !!held || busy || !view, problem: setProblem, placed: around?.placeholder });

  const rewind = useRewind({ conversation, view, field, offered: around?.rewind ?? [], setText, problem: setProblem, disabled: !!held || busy || !view });

  const goalTick = useGoalTick({ s, provider: session.provider, text, offered: !session.parent && remote.some((cmd) => cmd.name === "goal") });

  async function run(name: string, args: string) {
    onSent();
    // A permissions command that names a mode goes the way a pick from the
    // mode list goes, so the provider's own warning comes first.
    if (name === "permissions" && mode.modes?.options.some((m) => m.id === args)) return mode.pick(args);
    await (name === "goal" && goalTick.on ? Chats.SetGoal(view, args) : Chats.Slash(view, name, args));
    goalTick.set(false);
  }

  const slash = useSlash({
    field, provider: name, commands: combined(local, controls, run), text, setText, whole: draft.whole, problem: setProblem, disabled: !!held || busy || !view,
  });

  // The first slash of a command gets the provider's own program ready, so
  // that a command only it has opens at once.
  const typing = text.startsWith("/");
  useEffect(() => {
    if (typing && view && !held) void Chats.Warm(view);
  }, [typing, view, held]);

  // A provider can announce commands after initialisation. Wait for the
  // requested name, and leave an unavailable command editable when a provider
  // at rest still does not offer it. One that is being set up is not at rest.
  const rests = doing.status === "idle" || doing.status === "done";
  useEffect(() => {
    const pending = firstCommands.get(session.id);
    if (!pending || !view || held) return;
    if (!pending.name) {
      firstCommands.delete(session.id);
      draft.setText("/");
    } else if (remote.some((cmd) => cmd.name === pending.name)) {
      firstCommands.delete(session.id);
      void (pending.check ? Chats.SetGoal(view, pending.args) : Chats.Slash(view, pending.name, pending.args)).catch((error) => setProblem(message(error)));
    } else if (rests) {
      const timer = window.setTimeout(() => {
        firstCommands.delete(session.id);
        if (!field.current?.value) {
          draft.setText(("/" + pending.name + " " + pending.args).trimEnd());
          goalTick.set(pending.check ?? false);
        }
        setProblem("/" + pending.name + " was not offered by " + name + ". No message was sent.");
      }, 10000);
      return () => clearTimeout(timer);
    }
  }, [session.id, name, view, remote, held, rests]);

  // A first message that could not be sent is put in the box, with the reason.
  const unsent = s.unsent[session.id];
  useEffect(() => {
    const taken = unsent && actions.takeUnsent(session.id);
    if (!taken) return;
    putBack(taken.draft);
    setProblem(taken.problem);
  }, [session.id, unsent]);

  // The message box is the place to type whenever this session is the one on screen. When a session
  // that was held can take messages again, the box takes the focus only if nothing else has it.
  const wasHeld = useRef(held);
  useEffect(() => {
    const freed = wasHeld.current !== "" && held === "";
    wasHeld.current = held;
    if (focused && (!freed || !document.activeElement || document.activeElement === document.body)) field.current?.focus();
  }, [focused, held]);

  // The box grows with its text up to the CSS max-height, then scrolls. Hold
  // the composer's current height while measuring so the chat above it does not
  // briefly expand and clamp scrollTop upward (which would unpin the scroll).
  const onResizeRef = useRef(onResize);
  onResizeRef.current = onResize;
  const fit = () => {
    const el = field.current;
    if (!el) return;
    const form = composerRef.current;
    const keep = form ? form.offsetHeight : 0;
    const scroll = el.scrollTop;
    if (form && keep > 0) form.style.minHeight = `${keep}px`;
    el.style.height = "auto";
    el.style.height = `${el.scrollHeight}px`;
    if (scroll > 0) el.scrollTop = scroll;
    if (form) form.style.minHeight = "";
    if (form && form.offsetHeight !== keep) onResizeRef.current?.();
  };
  useLayoutEffect(fit, [text]);
  useLayoutEffect(() => {
    onResizeRef.current?.();
  }, [attachments.length, around?.queue?.length, around?.tasks?.length, slash.hint, goalTick.shown, problem]);
  useEffect(() => {
    const el = field.current;
    if (!el) return;
    let width = el.clientWidth;
    const observer = new ResizeObserver(() => {
      if (el.clientWidth === width) return;
      width = el.clientWidth;
      fit();
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  // A draft that starts with "!" is a shell command, as in the providers' terminals.
  const shell = text.startsWith("!") && !attachments.length;
  const canSteer = !shell && doing.status === "working" && (session.provider === "codex" || session.provider === "antigravity");
  const canSteerQueued = session.provider === "antigravity" && canSteer && !!around?.queue?.length;

  async function steerQueued() {
    if (!canSteerQueued || busy || held || !view) return;
    setBusy(true);
    setProblem("");
    onSent();
    try {
      await Chats.SteerQueued(view);
    } catch (error) {
      setProblem(message(error));
    } finally {
      setBusy(false);
      field.current?.focus();
    }
  }

  function steerNow() {
    if (textRef.current.trim() || attachmentsRef.current.length) void send("steer");
    else if (canSteerQueued) void steerQueued();
  }

  const steerNowRef = useRef(steerNow);
  steerNowRef.current = steerNow;

  // Option+M sends Antigravity's draft or queued messages straight into the
  // running turn even when focus moved out of the composer box.
  useEffect(() => {
    if (!focused || session.provider !== "antigravity" || !canSteer) return;
    const onWindowKey = (event: KeyboardEvent) => {
      if (!event.altKey || event.metaKey || event.ctrlKey || event.code !== "KeyM") return;
      if (event.target === field.current || document.querySelector("dialog[open]")) return;
      event.preventDefault();
      steerNowRef.current();
    };
    window.addEventListener("keydown", onWindowKey);
    return () => window.removeEventListener("keydown", onWindowKey);
  }, [focused, session.provider, canSteer]);

  // send passes the draft on. While Codex works, a message is steered into
  // the running turn or queued behind it, as its terminal does with Enter
  // and Tab: a message Codex cannot steer in is queued.
  async function send(how: "send" | "steer" | "queue" = "send") {
    if ((!text.trim() && !attachments.length) || busy || held || !view || draft.loading) return;
    if (slash.submit()) return;
    // Long pastes held as placeholders go whole.
    const typed = draft.current;
    const full = draft.whole(typed.text);
    const sent = { ...typed, text: full };
    const waits = session.provider === "codex" && doing.status === "working";
    setBusy(true);
    setProblem("");
    onSent();
    try {
      if (shell) {
        // A line that starts with "!" is the person's own shell command,
        // run the way the provider's terminal runs one. It is no message.
        await Chats.Shell(view, full.slice(1).trim());
      } else if (how === "steer") {
        await Chats.SendDraft(view, { ...sent, steer: true }).catch((error) => {
          if (!waits) throw error;
          return Chats.SendDraft(view, { ...sent, steer: false });
        });
      } else if (how === "queue" || waits || attachments.length || new TextEncoder().encode(full).length > 4000) {
        await Chats.SendDraft(view, { ...sent, steer: false });
      } else {
        await Chats.Send(view, full);
      }
      draft.sent(sent, true, typed);
    } catch (error) {
      setProblem(message(error));
    } finally {
      setBusy(false);
      field.current?.focus();
    }
  }

  function onKeyDown(event: ReactKeyboardEvent<HTMLTextAreaElement>) {
    if (rewind.key(event) || slash.key(event) || draft.key(event) || mode.key(event)) return;
    if (shell && event.key === "Escape" && text.trim() === "!") {
      // Esc on an empty shell line leaves shell mode, as in the terminals.
      event.preventDefault();
      setText("");
      return;
    }
    const provider = session.provider;
    const working = doing.status === "working";
    const bare = !event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey;
    const control = event.ctrlKey && !event.metaKey && !event.altKey && !event.shiftKey;
    const box = event.currentTarget;
    const [from, to] = [box.selectionStart, box.selectionEnd];
    const done = () => event.preventDefault();
    if (keys) {
      setKeys(false);
      if (event.key === "Escape" || event.key === "?") return done();
    }
    if (event.key === "?" && !text && !attachments.length && !event.metaKey && !event.ctrlKey && !event.altKey) {
      // A question mark in an empty box lists the keys, as in the terminals.
      setKeys(true);
      return done();
    }
    if ((event.key === "Escape" && bare) || (control && event.key === "c" && from === to)) {
      // Esc and Ctrl+C stop the turn. With nothing running, Ctrl+C clears
      // the draft, and so does a second Esc in Claude Code and Antigravity.
      if (working) void Chats.Stop(view).catch((error) => setProblem(message(error)));
      else if (!text && event.key === "Escape" && around?.rewind?.length && !attachments.length) {
        // Esc twice in an empty box goes back to an earlier message.
        if (Date.now() - escaped.current < 700) { escaped.current = 0; rewind.open(); } else escaped.current = Date.now();
      } else if (!text) return;
      else if (event.key === "c" || (provider !== "codex" && Date.now() - escaped.current < 700)) setText("");
      else escaped.current = Date.now();
      return done();
    }
    if ((event.key === "Enter" && event.altKey && !event.metaKey) || (control && event.key === "j")) {
      edit(from, to, "\n");
      return done();
    }
    if (event.key === "Enter" && bare && provider !== "codex" && from === to && text[from - 1] === "\\") {
      // A backslash before Enter makes a new line.
      edit(from - 1, to, "\n");
      return done();
    }
    if (control && (event.key === "u" || event.key === "w")) {
      // Ctrl+U deletes back to the start of the line, and Ctrl+W the word before the caret.
      const before = text.slice(0, from);
      const start = event.key === "u" ? before.lastIndexOf("\n") + 1 : before.length - (/\S+\s*$/.exec(before)?.[0].length ?? 0);
      edit(Math.min(start, from), to, "");
      return done();
    }
    if (provider === "claude" && event.altKey && !event.ctrlKey && !event.metaKey && event.code === "KeyP" && slash.openPicker("model")) {
      return done();
    }
    if (provider === "claude" && event.altKey && !event.ctrlKey && !event.metaKey && (event.code === "KeyT" || event.code === "KeyO") && view) {
      const name = event.code === "KeyT" ? "thinking" : "fast";
      const command = remote.find((cmd) => cmd.name === name);
      if (!command) setProblem(name === "fast" ? "Fast mode is unavailable for this Claude Code session." : "This Claude Code session did not offer a thinking control.");
      else void run(name, command.current === "on" || command.current === "cooldown" ? "off" : "on").catch((error) => setProblem(message(error)));
      return done();
    }
    if (provider === "claude" && control && event.code === "KeyX" && view) {
      chord.current = Date.now();
      return done();
    }
    if (provider === "claude" && control && event.code === "KeyK" && Date.now() - chord.current < 1200 && view) {
      chord.current = 0;
      if (Date.now() - killChord.current < 1500) {
        killChord.current = 0;
        void run("tasks", "stop-all").catch((error) => setProblem(message(error)));
      } else {
        killChord.current = Date.now();
        setProblem("Press Ctrl+X Ctrl+K again to stop all background tasks.");
      }
      return done();
    }
    const backgroundKey = control && event.code === "KeyB";
    if (provider === "claude" && backgroundKey && working && view && remote.some((cmd) => cmd.name === "background")) {
      chord.current = 0;
      void run("background", "").catch((error) => setProblem(message(error)));
      return done();
    }
    if (provider === "codex" && event.altKey && !event.metaKey && !event.ctrlKey && (event.code === "Comma" || event.code === "Period")) {
      // Alt+, and Alt+. step Codex's reasoning effort down and up.
      const effort = remote.find((cmd) => cmd.name === "effort");
      const levels = effort?.choices ?? [];
      const next = levels[levels.findIndex((level) => level.id === effort?.current) + (event.code === "Period" ? 1 : -1)];
      if (effort && next) void Chats.Slash(view, "effort", next.id).catch((error) => setProblem(message(error)));
      return done();
    }
    if (provider === "antigravity" && event.altKey && !event.metaKey && !event.ctrlKey && event.code === "KeyM" && canSteer) {
      // Option+M sends the draft or queued messages straight into the running turn.
      steerNow();
      return done();
    }
    if (event.key === "ArrowUp" && event.altKey && !event.metaKey && !event.ctrlKey && around?.queue?.length) {
      // Alt+Up takes the last queued message back into the box.
      const last = around.queue[around.queue.length - 1];
      void takeBack(last.id, last.text);
      return done();
    }
    if (around?.suggestion && !text && !attachments.length && bare && (event.key === "Tab" || event.key === "ArrowRight")) {
      // Tab or Right takes the prompt the provider suggests, as in its terminal.
      setText(around.suggestion);
      return done();
    }
    if (provider === "codex" && control && event.key === "/" && !text && !attachments.length) {
      // Ctrl+/ opens Codex's /side conversation prompt.
      setText("/side ");
      return done();
    }
    if (provider === "codex" && event.altKey && !event.metaKey && !event.ctrlKey && !text && !attachments.length && (event.key === "ArrowLeft" || event.key === "ArrowRight") && view) {
      // Alt+Left and Alt+Right cycle through subagent views in Codex.
      void Chats.Slash(view, "subagents", event.key === "ArrowRight" ? "next" : "prev").catch((error) => setProblem(message(error)));
      return done();
    }
    if (provider === "codex" && event.key === "F8" && bare) {
      // F8 toggles voice dictation in Codex.
      voice.toggle();
      return done();
    }
    if (provider === "antigravity" && event.key === "F5" && bare) {
      // F5 toggles voice dictation in Antigravity.
      voice.toggle();
      return done();
    }
    if (provider === "claude" && event.key === " " && bare && (pttActive.current || (ptt.current !== null && event.repeat))) {
      return done();
    }
    if (provider === "claude" && event.key === " " && bare && !text && !attachments.length && !event.repeat && !voice.listening) {
      // Hold Space on an empty box for push-to-talk dictation.
      ptt.current = window.setTimeout(() => {
        ptt.current = null;
        pttActive.current = true;
        if ((field.current?.value ?? "").trim() === "") setText("");
        voice.start();
      }, 450);
    }
    if (provider === "codex" && event.key === "F2" && bare) {
      // F2 opens Codex's warnings.
      void Chats.Slash(view, "warnings", "").catch((error) => setProblem(message(error)));
      return done();
    }
    if (provider === "codex" && event.key === "Tab" && bare && (text.trim() || attachments.length)) {
      // Tab queues the message behind the running turn, and sends it when nothing runs.
      void send(working ? "queue" : "send");
      return done();
    }
    if (event.key === "Enter" && !event.shiftKey) {
      event.preventDefault();
      void send(provider === "codex" && working && !shell ? "steer" : "send");
    }
  }

  // putBack puts a message that was not sent in the box, below any draft already there.
  function putBack(back: Unsent["draft"]) {
    draft.store({
      text: [textRef.current, back.text].filter((part) => part.trim()).join("\n"),
      attachments: [...attachmentsRef.current, ...(back.attachments ?? [])],
    });
  }

  // takeBack takes a queued message out of the provider's queue, so that it
  // is never sent, and puts it in the box to be changed. queued is the
  // message as the list shows it, cut to a line.
  async function takeBack(id: string, queued: string) {
    setProblem("");
    try {
      const back = (await Chats.Unqueue(view, id)) ?? { text: queued, attachments: [] };
      putBack(back);
      field.current?.focus();
    } catch (error) {
      setProblem(message(error));
    }
  }

  // edit replaces part of the draft and leaves the caret after what was put
  // in. The caret is placed as the new text is drawn, before the next key.
  function edit(from: number, to: number, insert: string) {
    caret.current = from + insert.length;
    setText(text.slice(0, from) + insert + text.slice(to));
  }

  useLayoutEffect(() => {
    if (caret.current === null) return;
    field.current?.setSelectionRange(caret.current, caret.current);
    caret.current = null;
  }, [text]);

  // The terminal's own hint for the moment: beside a draft while a turn
  // runs, or under an empty box.
  const drafting = text.trim() !== "" || attachments.length > 0;
  const hint = held || shell ? "" : drafting ? (doing.status === "working" ? around?.drafting : "") : around?.empty;
  const cannotSend = !!held || busy || !view || draft.loading || (!text.trim() && !attachments.length) || (shell && text.trim() === "!");
  return (
    <form
      ref={composerRef}
      className={draft.dropping ? "composer dropping" : "composer"}
      {...draft.dragProps}
      onSubmit={(event) => {
        event.preventDefault();
        void send();
      }}
    >
      {rewind.menu || mode.menu || (slash.picking && slash.menu) || draft.menu || slash.menu || (keys && <Shortcuts provider={session.provider} />)}
      <CommandPanel conversation={conversation} view={view} provider={name} field={field} />
      {!!around?.tasks?.length && (
        <div className="bgtasks" role="group" aria-label="Background tasks">
          <p>{around.tasks.length} background {around.tasks.length === 1 ? "task" : "tasks"}</p>
          <ul>
            {around.tasks.map((task) => (
              <li key={task.id}>
                <span className="what" title={task.label}>{task.label}</span>
                {task.kind && <small>{task.kind}</small>}
                {task.viewCommand && (
                  <button type="button" className="taskbtn" title="View output" disabled={!view} onClick={() => void Chats.Slash(view, task.viewCommand!, task.viewArgs ?? "").catch((error) => setProblem(message(error)))}>
                    Output
                  </button>
                )}
                {task.stopCommand && (
                  <button type="button" className="taskbtn" title="Stop task" disabled={!view} onClick={() => void Chats.Slash(view, task.stopCommand!, task.stopArgs ?? "").catch((error) => setProblem(message(error)))}>
                    Stop
                  </button>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
      {!!around?.queue?.length && (
        <div className="queued" role="group" aria-label={around.queueTitle || "Queued messages"}>
          <p>{around.queueTitle || "Queued messages"}{canSteerQueued ? " · Option+M to send now" : ""}</p>
          <ul>
            {around.queue.map((waiting) => (
              <li key={waiting.id}>
                <span aria-hidden="true">↳</span>
                <span className="what">{waiting.text}</span>
                <button type="button" className="mini" title="Take this message back" aria-label={"Take back: " + waiting.text} disabled={!view} onClick={() => void takeBack(waiting.id, waiting.text)}>
                  <Icon name="x" />
                </button>
              </li>
            ))}
          </ul>
        </div>
      )}
      <textarea
        ref={field}
        className={shell ? "field shell" : "field"}
        name="message"
        rows={1}
        autoComplete="off"
        spellCheck
        {...slash.input}
        {...draft.input}
        onBlur={() => { slash.input.onBlur(); draft.blur(); mode.blur(); clearPTT(); }}
        aria-label={`Message ${name} in ${session.title}`}
        placeholder={held || around?.suggestion || around?.placeholder || `Message ${name}`}
        disabled={!!held}
        value={text}
        onKeyDown={onKeyDown}
        onKeyUp={(event) => {
          if (event.key !== " ") return;
          clearPTT();
        }}
      />
      {draft.chips}
      <div className="between">
        <span title={session.worktree || workspace?.path}>
          <Icon name={branch ? "branch" : "folder"} />
          {branch || workspace?.path}
        </span>
        <span>
          <Agent provider={session.provider} />
          {name}
        </span>
        {mode.line}
        {around?.goal && <span className="around goal" title={around.goal}>Goal: {around.goal}</span>}
        <GoalPending session={session} problem={setProblem} />
        {around?.items?.map((item) => <span className="around" key={item}>{item}</span>)}
        <div className="right">
        {hint && <span className="around hint">{hint}</span>}
        {shell ? <span className="shellmode">Shell mode</span> : voice.listening ? <span className="around voiceon" role="status">{voice.interim ? "Listening: " + voice.interim : "Listening…"}</span> : around?.meter && <ContextMeter meter={around.meter} context={around.context} />}
        <button type="button" className={voice.listening ? "mini voiceon" : "mini"} title={voice.listening ? "Stop voice dictation" : "Voice dictation (/voice)"} aria-label={voice.listening ? "Stop voice dictation" : "Voice dictation"} aria-pressed={voice.listening} disabled={!!held || busy || !view} onClick={voice.toggle}>
          <Icon name="mic" />
        </button>
        {draft.picker}
        {canSteer && (
          <button
            type="button"
            className="line steer"
            title={session.provider === "codex" ? "Steer the running turn (Return). Tab queues the message behind it" : "Send draft or queued messages now (Option+M)"}
            disabled={session.provider === "antigravity" && canSteerQueued && !drafting ? (!!held || busy || !view) : cannotSend}
            onClick={steerNow}
          >
            Steer
          </button>
        )}
        <button type="submit" className="solid send" aria-label="Send" disabled={cannotSend}>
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
    </form>
  );
}
