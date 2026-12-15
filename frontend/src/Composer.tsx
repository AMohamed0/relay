// The message box at the foot of a session. It sends text to the provider,
// and a line that starts with "/" can open a Relay command instead.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent } from "react";
import { Chats } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Agent, Icon } from "./icons";
import { actions, message } from "./state";
import type { Session, State } from "./state";
import { providerName } from "./App";
import type { Dialog } from "./App";
import "./composer.css";

// Relay commands run in the window. None of them sends text to the provider.
// To add one, add an entry here.
type Run = { session: Session; open: (dialog: Dialog) => void };
type RelayCommand = {
  name: string;
  summary: string;
  // when hides a command that does not apply to this session. Omitted means always.
  when?: (session: Session) => boolean;
  run: (ctx: Run) => void | Promise<void>;
};

const commands: RelayCommand[] = [
  { name: "new", summary: "Start a session in this workspace", run: () => actions.newSession() },
  { name: "settings", summary: "Open settings", run: ({ open }) => open({ kind: "settings" }) },
  { name: "search", summary: "Find a session by name", run: ({ open }) => open({ kind: "search" }) },
  {
    name: "find",
    summary: "Find text in this session",
    run: () => {
      window.dispatchEvent(new Event("relay:find"));
    },
  },
  { name: "inspector", summary: "Show or hide the inspector", run: () => actions.inspector() },
  { name: "rename", summary: "Rename this session", run: ({ session, open }) => open({ kind: "rename", session }) },
  { name: "handoff", summary: "Hand this work to another session", run: ({ session, open }) => open({ kind: "handoff", session }) },
  { name: "checkpoint", summary: "Save a checkpoint of this session", run: ({ session, open }) => open({ kind: "checkpoint", session }) },
  { name: "end", summary: "End this session", run: ({ session, open }) => open({ kind: "end", session }) },
  { name: "resume", summary: "Carry on the same conversation", when: (s) => !s.live && s.resumable, run: ({ session }) => actions.resume(session.id) },
  { name: "restart", summary: "Start again in a new conversation", when: (s) => !s.live && !s.resumable, run: ({ session }) => actions.restart(session.id) },
];

// A command line is "/" and letters with no space yet. Anything else is a message.
function commandQuery(text: string): string | null {
  if (!text.startsWith("/") || /\s/.test(text)) return null;
  return text.slice(1).toLowerCase();
}

// hold says why a message cannot be sent right now, or nothing when it can. A provider that is
// working takes a message and keeps it for its next turn, and one that waits for an answer takes
// a message too: a message is never an answer.
function hold(session: Session): string {
  if (!session.live) return "Not running";
  if (session.parked) return "Parked: its work was handed to another session";
  return "";
}

// view is the open conversation the message goes through. It is empty for the moment it takes to open.
export function Composer({ s, session, view, focused, open, onSent }: { s: State; session: Session; view: string; focused: boolean; open: (dialog: Dialog) => void; onSent: () => void }) {
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  // active is the highlighted command in the menu. closed is the text the person dismissed the menu for.
  const [active, setActive] = useState(0);
  const [closed, setClosed] = useState<string | null>(null);
  const field = useRef<HTMLTextAreaElement>(null);
  const name = providerName(s, session.provider);
  const held = hold(session);
  const workspace = s.workspaces.find((w) => w.id === session.workspace);
  const branch = session.branch || s.repos[session.workspace]?.branch;

  const query = commandQuery(text);
  const items = query === null ? [] : commands.filter((cmd) => (!cmd.when || cmd.when(session)) && cmd.name.startsWith(query));
  const menuOpen = items.length > 0 && closed !== text && !held;
  const current = Math.min(active, Math.max(items.length - 1, 0));
  const listId = `slash-${session.id}`;
  const optionId = (i: number) => `${listId}-${i}`;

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

  // Keep the highlighted command in view when the list scrolls.
  useEffect(() => {
    if (menuOpen) document.getElementById(optionId(current))?.scrollIntoView({ block: "nearest" });
    // optionId depends only on listId, which the effect does not need to track.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [current, menuOpen]);

  async function send() {
    if (!text.trim() || busy || held || !view) return;
    const sent = text;
    setBusy(true);
    setProblem("");
    // Said before the message goes, not after: what the provider's side makes of this
    // message, a refusal included, can come back before the call itself returns.
    onSent();
    try {
      await Chats.Send(view, sent);
      // What the person wrote while the message was on its way stays in the box.
      setText((now) => (now === sent ? "" : now));
    } catch (error) {
      setProblem(message(error));
    }
    setBusy(false);
    field.current?.focus();
  }

  async function runCommand(cmd: RelayCommand) {
    setText("");
    setClosed(null);
    setProblem("");
    try {
      await cmd.run({ session, open });
    } catch (error) {
      setProblem(message(error));
    }
  }

  function onKeyDown(event: ReactKeyboardEvent<HTMLTextAreaElement>) {
    // The IME is still composing when Enter confirms a character. That Enter is not a send.
    // WebKit ends the composition before this keydown, so isComposing is already false there: key code 229 is what marks it.
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (menuOpen) {
      if (event.key === "ArrowDown" || event.key === "ArrowUp") {
        event.preventDefault();
        const step = event.key === "ArrowDown" ? 1 : -1;
        setActive((current + step + items.length) % items.length);
      } else if (event.key === "Escape") {
        event.preventDefault();
        setClosed(text);
      } else if ((event.key === "Enter" && !event.shiftKey) || event.key === "Tab") {
        event.preventDefault();
        void runCommand(items[current]);
      }
      return;
    }
    if (event.key === "Enter" && !event.shiftKey) {
      event.preventDefault();
      void send();
    }
  }

  return (
    <form
      className="composer"
      onSubmit={(event) => {
        event.preventDefault();
        void send();
      }}
    >
      {menuOpen && (
        <div className="slash">
          <ul role="listbox" id={listId} aria-label="Commands">
            {items.map((cmd, i) => (
              <li
                key={cmd.name}
                id={optionId(i)}
                role="option"
                aria-selected={i === current}
                className={i === current ? "on" : undefined}
                onMouseDown={(event) => {
                  event.preventDefault();
                  void runCommand(cmd);
                }}
                onMouseMove={() => setActive(i)}
              >
                <b>/{cmd.name}</b>
                <span>{cmd.summary}</span>
              </li>
            ))}
          </ul>
          <p className="slashhint">Other slash commands go to {name}.</p>
        </div>
      )}
      <textarea
        ref={field}
        className="field"
        name="message"
        rows={1}
        maxLength={4000}
        autoComplete="off"
        spellCheck
        role="combobox"
        aria-label={`Message ${name} in ${session.title}`}
        aria-autocomplete="list"
        aria-expanded={menuOpen}
        aria-controls={menuOpen ? listId : undefined}
        aria-activedescendant={menuOpen ? optionId(current) : undefined}
        placeholder={held || `Message ${name}`}
        disabled={!!held}
        value={text}
        onChange={(event) => {
          setText(event.target.value);
          setActive(0);
        }}
        onKeyDown={onKeyDown}
      />
      <div className="between">
        <span title={session.worktree || workspace?.path}>
          <Icon name={branch ? "branch" : "folder"} />
          {branch || workspace?.path}
        </span>
        <span>
          <Agent provider={session.provider} />
          {name}
        </span>
        <span className="gap" />
        <button type="submit" className="solid send" aria-label="Send" disabled={!!held || busy || !view || !text.trim()}>
          <Icon name="up" width={2.2} />
        </button>
      </div>
      {problem && (
        <p className="problem" role="alert">
          {problem}
        </p>
      )}
    </form>
  );
}
