// One session on screen: who runs it, the provider's own screen, and a box
// to send it a message.
import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Terminal } from "@xterm/xterm";
import type { ITheme } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { Events } from "@wailsio/runtime";
import { RelayScreenEnded, RelayScreenPainted } from "../bindings/events";
import { Screens, Sessions } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Paint } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Agent, Icon } from "./icons";
import { actions, message } from "./state";
import type { Session, State } from "./state";
import { stateOf, states } from "./status";
import { providerName } from "./App";
import type { Dialog } from "./App";
import { delegatedBy } from "./Delegations";

// The sixteen terminal colours for each theme, chosen to sit with the design's palette.
// Bright black is the quiet one: programs paint bars with it, such as the one Claude Code
// puts behind a sent message. Text in it is lifted by the contrast floor below.
const midnight = {
  black: "#1b1f31", red: "#ec9fa8", green: "#8bcfb8", yellow: "#e6b889", blue: "#abbbe8", magenta: "#b8b6da", cyan: "#9fd3e0", white: "#d2d6e7",
  brightBlack: "#343b59", brightRed: "#f4b6bd", brightGreen: "#a6dcc9", brightYellow: "#efcba4", brightBlue: "#c3ccef", brightMagenta: "#cdcbe8", brightCyan: "#b9e0ea", brightWhite: "#f6f7fc",
};
const paper = {
  black: "#20201e", red: "#ac3e34", green: "#20724d", yellow: "#a55112", blue: "#295e9e", magenta: "#7353a5", cyan: "#1f6f7a", white: "#6a6966",
  brightBlack: "#e7e5e1", brightRed: "#c74124", brightGreen: "#2a8a5f", brightYellow: "#b8621c", brightBlue: "#3a72b8", brightMagenta: "#8565b8", brightCyan: "#2a8794", brightWhite: "#42413f",
};

// look reads the theme the page is in, so the screen matches the window around it.
function look(theme: State["theme"]): ITheme {
  const style = getComputedStyle(document.body);
  const pick = (name: string) => style.getPropertyValue(name).trim();
  return {
    ...(theme === "paper" ? paper : midnight),
    background: pick("--base"),
    foreground: pick("--text"),
    cursor: pick("--fg"),
    cursorAccent: pick("--base"),
    selectionBackground: pick("--bar"),
  };
}

const bytesOf = (base64: string) => Uint8Array.from(atob(base64), (c) => c.charCodeAt(0));
// A long paste is encoded in pieces: one call cannot take that many arguments.
function base64Of(bytes: Uint8Array): string {
  let binary = "";
  for (let at = 0; at < bytes.length; at += 8192) binary += String.fromCharCode(...bytes.subarray(at, at + 8192));
  return btoa(binary);
}
const encoder = new TextEncoder();

// Screen shows a session's terminal and types into it. Leaving it closes the
// view only: the program keeps running in the core.
function Screen({ session, theme, focused, parked, onEnded }: { session: string; theme: State["theme"]; focused: boolean; parked: boolean; onEnded: () => void }) {
  const host = useRef<HTMLDivElement>(null);
  const terminal = useRef<Terminal | null>(null);

  useEffect(() => {
    const term = new Terminal({
      fontFamily: 'ui-monospace, "SF Mono", Menlo, monospace',
      fontSize: 13,
      // Any taller and the lines of a program's boxes and borders stop joining up.
      lineHeight: 1,
      scrollback: 5000,
      macOptionIsMeta: true,
      // Text stays readable on whatever a program paints behind it.
      minimumContrastRatio: 4.5,
      theme: look(theme),
      disableStdin: parked,
    });
    terminal.current = term;
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(host.current!);
    fit.fit();
    // The window's own shortcuts pass through the terminal untouched.
    term.attachCustomKeyEventHandler((event) => !(event.metaKey && (event.key === "n" || event.key === "k")));

    let view = "";
    let closed = false;
    let retry = 0;
    // Paints can arrive before Open returns the view's ID. They wait here.
    let early: Paint[] = [];
    const show = (paint: Paint) => {
      const bytes = bytesOf(paint.data);
      // Telling Go what has been drawn is what lets a fast program keep going
      // without flooding the window.
      term.write(bytes, () => void Screens.Shown(paint.view, bytes.length));
    };
    const offPaint = Events.On(RelayScreenPainted, (event) => {
      if (!view) early.push(event.data);
      else if (event.data.view === view) show(event.data);
    });
    const offEnd = Events.On(RelayScreenEnded, (event) => {
      if (view && event.data === view) onEnded();
    });
    Screens.Open(session, term.cols, term.rows).then(
      (id) => {
        if (closed) return void Screens.Close(id);
        view = id;
        for (const paint of early) if (paint.view === id) show(paint);
        early = [];
        if (focused) term.focus();
      },
      // The core refused, most likely because the program just ended. Look
      // again in a moment instead of asking in a tight loop.
      () => {
        if (!closed) retry = window.setTimeout(onEnded, 1000);
      },
    );

    const typed = term.onData((text) => view && void Screens.Type(view, base64Of(encoder.encode(text))));
    const typedBytes = term.onBinary((binary) => view && void Screens.Type(view, btoa(binary)));
    const resized = term.onResize(({ cols, rows }) => view && void Screens.Resize(view, cols, rows));
    const onFocus = () => view && void Screens.Focus(view, true);
    const onBlur = () => view && void Screens.Focus(view, false);
    term.textarea?.addEventListener("focus", onFocus);
    term.textarea?.addEventListener("blur", onBlur);
    // Refit on the next frame, so a drag of the window edge costs one fit per frame.
    let frame = 0;
    const observer = new ResizeObserver(() => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => fit.fit());
    });
    observer.observe(host.current!);

    return () => {
      closed = true;
      clearTimeout(retry);
      cancelAnimationFrame(frame);
      observer.disconnect();
      offPaint();
      offEnd();
      typed.dispose();
      typedBytes.dispose();
      resized.dispose();
      if (view) void Screens.Close(view);
      term.dispose();
      terminal.current = null;
    };
    // The theme is applied below without reopening the view.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [session]);

  useEffect(() => {
    if (terminal.current) terminal.current.options.theme = look(theme);
  }, [theme]);

  // A parked session's screen is for reading. Relay refuses its typing too.
  useEffect(() => {
    if (terminal.current) terminal.current.options.disableStdin = parked;
  }, [parked]);

  return (
    <div className="screen">
      <div ref={host} role="group" aria-label="Session screen" />
    </div>
  );
}

// why says in plain words why a program is no longer running.
function why(session: Session): string {
  if (!session.terminal) return "Its program is not running. This happens after the Mac restarts.";
  if (session.signal != null) return `Its program was stopped by signal ${session.signal}.`;
  if (session.exitCode != null && session.exitCode !== 0) return `Its program ended with exit code ${session.exitCode}.`;
  return "Its program ended.";
}

function Gone({ s, session }: { s: State; session: Session }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const name = providerName(s, session.provider);
  async function run(work: () => Promise<void>) {
    setBusy(true);
    setProblem("");
    try {
      await work();
    } catch (error) {
      setProblem(message(error));
    }
    setBusy(false);
  }
  return (
    <div className="gone">
      <section className="callout" aria-label="Session stopped">
        <h4>Not running</h4>
        <p>
          {why(session)}{" "}
          {session.resumable
            ? `Resume starts ${name} again and carries on the same conversation.`
            : `${name} never reported a conversation to carry on, so starting again begins a new one in this session.`}
        </p>
        <div className="buttons">
          {session.resumable ? (
            <button type="button" className="solid" disabled={busy} onClick={() => void run(() => actions.resume(session.id))}>
              Resume
            </button>
          ) : (
            <button type="button" className="solid" disabled={busy} onClick={() => void run(() => actions.restart(session.id))}>
              Start again
            </button>
          )}
          <button type="button" className="line" disabled={busy} onClick={() => void run(() => actions.end(session.id))}>
            End session
          </button>
        </div>
        {problem && (
          <p className="problem" role="alert">
            {problem}
          </p>
        )}
      </section>
    </div>
  );
}

// hold says why a message cannot be sent right now, or nothing when it can.
function hold(session: Session): string {
  if (!session.live) return "Not running";
  if (session.parked) return "Parked: its work was handed to another session";
  if (session.status === "blocked") return session.kind === "permission" ? "Answer the approval in the session first" : "Answer in the session first";
  return "";
}

function Composer({ s, session }: { s: State; session: Session }) {
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const name = providerName(s, session.provider);
  const held = hold(session);
  const workspace = s.workspaces.find((w) => w.id === session.workspace);
  const branch = session.branch || s.repos[session.workspace]?.branch;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!text.trim() || busy || held) return;
    setBusy(true);
    setProblem("");
    try {
      await Sessions.Send(session.id, text);
      setText("");
    } catch (error) {
      setProblem(message(error));
    }
    setBusy(false);
  }

  return (
    <form className="composer" onSubmit={submit}>
      <div className="prompt">
        <b>❯</b>
        <input name="message" maxLength={4000} autoComplete="off" aria-label={`Message ${name} in ${session.title}`} placeholder={held || "Message " + name} disabled={!!held || busy} value={text} onChange={(event) => setText(event.target.value)} />
      </div>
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
        <button type="submit" className="solid send" aria-label="Send" disabled={!!held || busy || !text.trim()}>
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

// LimitNotice says when a session's provider is at the end of its allowance,
// and offers the handoff. Nothing moves until the person has read and
// approved it, unless they switched Autopilot on for the workspace.
function LimitNotice({ s, session, open }: { s: State; session: Session; open: (dialog: Dialog) => void }) {
  // Limits kept for one group of models are left out: Relay cannot tell which group a session draws on.
  const allowance = s.usage.find((one) => one.provider === session.provider && one.group === "" && one.known && (one.blocked || one.percent <= 5));
  if (!allowance || session.parked || session.ended) return null;
  const name = providerName(s, session.provider);
  const auto = s.workspaces.find((w) => w.id === session.workspace)?.autopilot ?? false;
  const title = allowance.blocked ? `${name} is out of allowance` : `${name} is almost out of allowance`;
  return (
    <div className={"callout " + (allowance.blocked ? "block" : "approval")} role="group" aria-label={title}>
      <h4>{title}</h4>
      <p>{allowance.why}</p>
      <div className="buttons">
        <button type="button" className="solid" onClick={() => open({ kind: "handoff", session })}>
          <Icon name="handoff" />
          Review handoff
        </button>
      </div>
      <small>{auto ? "Autopilot is on for this workspace: Relay hands this work on by itself once the session is at rest." : "Nothing is handed off without your approval."}</small>
    </div>
  );
}

export function Pane({ s, session, split, focused, open }: { s: State; session: Session; split: boolean; focused: boolean; open: (dialog: Dialog) => void }) {
  const state = stateOf(session);
  // ended counts views that closed under the person, so a new one opens when the program is back.
  const [ended, setEnded] = useState(0);
  // A blocked provider says what it waits for, in its status or in its report.
  const waitsFor = session.status === "blocked" ? session.message || session.asks : "";
  // A working delegation is marked as delegated in the list. Here it says what it does and for whom.
  const name = state === "worker" ? states.running.name : states[state].name;
  const detail = [name, waitsFor, delegatedBy(s, session)].filter(Boolean).join(" · ");
  return (
    <section className="pane" aria-label={session.title}>
      <div className="panehead">
        <Agent provider={session.provider} />
        <strong>{providerName(s, session.provider)}</strong>
        <span className="muted">{detail}</span>
        <span className="gap" />
        {split && !focused && (
          <button type="button" className="line" onClick={() => actions.pick(session)}>
            Focus
          </button>
        )}
      </div>
      {session.live ? (
        <Screen key={session.terminal + ":" + ended} session={session.id} theme={s.theme} focused={focused} parked={session.parked} onEnded={() => setEnded((n) => n + 1)} />
      ) : (
        <Gone s={s} session={session} />
      )}
      <LimitNotice s={s} session={session} open={open} />
      <Composer s={s} session={session} />
    </section>
  );
}
