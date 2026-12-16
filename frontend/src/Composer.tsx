// The message box at the foot of a session. It sends text to the provider,
// and a line that starts with "/" can open a Relay command instead.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent } from "react";
import { Chats } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Agent, Icon } from "./icons";
import { actions, firstCommands, firstDrafts, message } from "./state";
import type { Session, State } from "./state";
import { providerName } from "./App";
import type { Dialog } from "./App";
import { maxDraftText, useDraft } from "./Draft";
import { useCommands, useDoing } from "./conversation";
import type { Conversation } from "./conversation";
import { combined, generalCommands, useSlash } from "./Slash";
import type { Action } from "./Slash";
import { useModes } from "./Modes";

// hold says why a message cannot be sent right now, or nothing when it can. A provider that is
// working takes a message and keeps it for its next turn, and one that waits for an answer takes
// a message too: a message is never an answer.
function hold(session: Session): string {
  if (!session.live) return "Not running";
  if (session.parked) return "Parked: its work was handed to another session";
  return "";
}

// view is the open conversation the message goes through. It is empty for the moment it takes to open.
export function Composer({ conversation, s, session, view, focused, open, onSent }: { conversation: Conversation; s: State; session: Session; view: string; focused: boolean; open: (dialog: Dialog) => void; onSent: () => void }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const field = useRef<HTMLTextAreaElement>(null);
  const name = providerName(s, session.provider);
  const held = hold(session);
  const workspace = s.workspaces.find((w) => w.id === session.workspace);
  const branch = session.branch || s.repos[session.workspace]?.branch;

  const remote = useCommands(conversation);
  const doing = useDoing(conversation);
  const draft = useDraft({ id: "session:" + session.id, field, workspace: session.workspace, session: session.id, provider: session.provider, disabled: !!held || busy || !view, problem: setProblem,
    skills: useMemo(() => remote.filter((cmd) => cmd.category === "skill").map((cmd) => cmd.name), [remote]),
  });
  const { text, attachments } = draft.current;
  const setText = draft.setText;
  const provider = s.providers.find((p) => p.id === session.provider);
  const controls = remote.map((cmd) => {
    if (cmd.choices?.length || cmd.name !== "model") return cmd;
    return { ...cmd, choices: provider?.models.map((m) => ({ id: m.id, label: m.name })) };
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
    ...generalCommands(open).filter((cmd) => cmd.name !== "usage" || !remote.some((c) => c.name === "usage")),
  ];
  if (session.provider === "claude") local.push({ name: "reset", description: "Start fresh and keep this session", run: actions.newSession });
  if (session.status === "working") local.push({ name: session.provider === "codex" ? "interrupt" : "stop", description: "Stop the current turn", run: () => Chats.Stop(view) });
  if (session.provider === "codex") {
    for (const alias of ["quit", "exit"]) local.push({ name: alias, description: "Review ending this session", run: () => open({ kind: "end", session }) });
  }

  const mode = useModes({ conversation, view, provider: name, field, disabled: !!held || busy || !view, problem: setProblem });

  async function run(name: string, args: string) {
    onSent();
    // A permissions command that names a mode goes the way a pick from the
    // mode list goes, so the provider's own warning comes first.
    if (name === "permissions" && mode.modes?.options.some((m) => m.id === args)) return mode.pick(args);
    await Chats.Slash(view, name, args);
  }

  const slash = useSlash({
    field, provider: name, commands: combined(local, controls, run), text, setText, problem: setProblem, disabled: !!held || busy || !view,
  });

  // A provider can announce commands after initialisation. Wait for the
  // requested name, and leave an unavailable command editable on timeout.
  useEffect(() => {
    const pending = firstCommands.get(session.id);
    if (!pending || !view || held) return;
    if (!pending.name) {
      firstCommands.delete(session.id);
      draft.setText("/");
    } else if (remote.some((cmd) => cmd.name === pending.name)) {
      firstCommands.delete(session.id);
      void Chats.Slash(view, pending.name, pending.args).catch((error) => setProblem(message(error)));
    } else {
      const timer = window.setTimeout(() => {
        firstCommands.delete(session.id);
        if (!field.current?.value) draft.setText(("/" + pending.name + " " + pending.args).trimEnd());
        setProblem("/" + pending.name + " was not offered by " + name + ". No message was sent.");
      }, 10000);
      return () => clearTimeout(timer);
    }
  }, [session.id, name, view, remote, held]);

  useEffect(() => {
    const pending = firstDrafts.get(session.id);
    if (!pending || !view || held || !["idle", "done"].includes(doing.status)) return;
    firstDrafts.delete(session.id);
    void Chats.SendDraft(view, pending).catch((error) => {
      if (!field.current?.value) draft.store(pending);
      setProblem(message(error));
    });
    // A pending first draft is claimed exactly once, when the session is ready.
  }, [session.id, view, held, doing.status]);

  // The message box is the place to type whenever this session is the one on screen. When a session
  // that was held can take messages again, the box takes the focus only if nothing else has it.
  const wasHeld = useRef(held);
  useEffect(() => {
    const freed = wasHeld.current !== "" && held === "";
    wasHeld.current = held;
    if (focused && (!freed || !document.activeElement || document.activeElement === document.body)) field.current?.focus();
  }, [focused, held]);

  // The box grows with its text up to the CSS max-height, then scrolls. It is measured again when the pane's width changes,
  // since that changes where lines wrap.
  const fit = () => {
    const el = field.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${el.scrollHeight}px`;
  };
  useLayoutEffect(fit, [text]);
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

  async function send(steer = false) {
    if ((!text.trim() && !attachments.length) || busy || held || !view || draft.loading) return;
    if (slash.submit()) return;
    const sent = draft.current;
    setBusy(true);
    setProblem("");
    onSent();
    try {
      if (shell) {
        // A line that starts with "!" is the person's own shell command,
        // run the way the provider's terminal runs one. It is no message.
        await Chats.Shell(view, text.slice(1).trim());
      } else if (steer || attachments.length || new TextEncoder().encode(text).length > 4000) {
        await Chats.SendDraft(view, { ...sent, steer });
      } else {
        await Chats.Send(view, text);
      }
      draft.sent(sent);
    } catch (error) {
      setProblem(message(error));
    } finally {
      setBusy(false);
      field.current?.focus();
    }
  }

  function onKeyDown(event: ReactKeyboardEvent<HTMLTextAreaElement>) {
    if (slash.key(event) || draft.key(event) || mode.key(event)) return;
    if (shell && event.key === "Escape" && text.trim() === "!") {
      // Esc on an empty shell line leaves shell mode, as in the terminals.
      event.preventDefault();
      setText("");
      return;
    }
    if (event.key === "Enter" && !event.shiftKey) {
      event.preventDefault();
      void send(event.altKey && canSteer);
    }
  }

  const cannotSend = !!held || busy || !view || draft.loading || (!text.trim() && !attachments.length) || (shell && text.trim() === "!");
  return (
    <form
      className="composer"
      onDragOver={(event) => { if (event.dataTransfer.types.includes("Files") && !held) event.preventDefault(); }}
      onDrop={draft.drop}
      onSubmit={(event) => {
        event.preventDefault();
        void send();
      }}
    >
      {mode.menu || draft.menu || slash.menu}
      <textarea
        ref={field}
        className={shell ? "field shell" : "field"}
        name="message"
        rows={1}
        maxLength={maxDraftText}
        autoComplete="off"
        spellCheck
        {...slash.input}
        {...draft.input}
        onBlur={() => { slash.input.onBlur(); draft.input.blur(); }}
        aria-label={`Message ${name} in ${session.title}`}
        placeholder={held || `Message ${name}`}
        disabled={!!held}
        value={text}
        onKeyDown={onKeyDown}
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
        <span className="gap" />
        {shell && <span className="shellmode">Shell mode</span>}
        {draft.picker}
        {canSteer && <button type="button" className="line steer" title="Steer current turn (Option+Return)" disabled={cannotSend} onClick={() => void send(true)}>Steer</button>}
        <button type="submit" className="solid send" aria-label="Send" disabled={cannotSend}>
          <Icon name="up" width={2.2} />
        </button>
      </div>
      {slash.hint && <small className="argument">{slash.hint}</small>}
      {problem && (
        <p className="problem" role="alert">
          {problem}
        </p>
      )}
    </form>
  );
}
