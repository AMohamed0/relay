// One session on screen: who runs it, the provider's own screen, and a box
// to send it a message.
import { useEffect, useRef, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent } from "react";
import { Terminal } from "@xterm/xterm";
import type { ITheme } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { SearchAddon } from "@xterm/addon-search";
import type { ISearchOptions } from "@xterm/addon-search";
import { Events } from "@wailsio/runtime";
import { RelayScreenEnded, RelayScreenPainted } from "../bindings/events";
import { Screens } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Paint } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Agent, Icon } from "./icons";
import { actions, message } from "./state";
import type { Session, State } from "./state";
import { states, stateOf } from "./status";
import { providerName } from "./App";
import type { Dialog } from "./App";
import { delegatedBy } from "./Delegations";
import { Composer } from "./Composer";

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

// pick reads one of the design's colour variables from the page.
function pick(name: string): string {
  return getComputedStyle(document.body).getPropertyValue(name).trim();
}

// look reads the theme the page is in, so the screen matches the window around it.
function look(theme: State["theme"]): ITheme {
  return {
    ...(theme === "paper" ? paper : midnight),
    background: pick("--base"),
    foreground: pick("--text"),
    cursor: pick("--fg"),
    cursorAccent: pick("--base"),
    selectionBackground: pick("--bar"),
  };
}

// findStyle colours the search highlights from the same variables, in the #RRGGBB form the search addon needs.
function findStyle(): ISearchOptions {
  return {
    decorations: {
      matchBackground: pick("--bar"),
      matchOverviewRuler: pick("--dim"),
      activeMatchBackground: pick("--line2"),
      activeMatchColorOverviewRuler: pick("--focus"),
    },
  };
}

// The window's menu owns these shortcuts, so the terminal must not type them.
const menuKeys = new Set([",", "n", "k", "i", "f", "[", "]"]);

const bytesOf = (base64: string) => Uint8Array.from(atob(base64), (c) => c.charCodeAt(0));
// A long paste is encoded in pieces: one call cannot take that many arguments.
function base64Of(bytes: Uint8Array): string {
  let binary = "";
  for (let at = 0; at < bytes.length; at += 8192) binary += String.fromCharCode(...bytes.subarray(at, at + 8192));
  return btoa(binary);
}
function joined(parts: Uint8Array[]): Uint8Array {
  const out = new Uint8Array(parts.reduce((total, part) => total + part.length, 0));
  let at = 0;
  for (const part of parts) {
    out.set(part, at);
    at += part.length;
  }
  return out;
}
const encoder = new TextEncoder();

type Finding = { nonce: number; query: string };
type Matches = { index: number; count: number };

// Screen shows a session's terminal and types into it. Leaving it closes the
// view only: the program keeps running in the core.
function Screen({ session, theme, focused, parked, answering, onEnded }: { session: string; theme: State["theme"]; focused: boolean; parked: boolean; answering: boolean; onEnded: () => void }) {
  const host = useRef<HTMLDivElement>(null);
  const terminal = useRef<Terminal | null>(null);
  const search = useRef<SearchAddon | null>(null);
  // finding is the find bar when it is open. Matches come from the search addon.
  const [finding, setFinding] = useState<Finding | null>(null);
  const [matches, setMatches] = useState<Matches>({ index: -1, count: 0 });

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
    const finder = new SearchAddon();
    term.loadAddon(finder);
    search.current = finder;
    const offMatches = finder.onDidChangeResults(({ resultIndex, resultCount }) => setMatches({ index: resultIndex, count: resultCount }));
    term.open(host.current!);
    fit.fit();
    term.attachCustomKeyEventHandler((event) => !(event.metaKey && menuKeys.has(event.key.toLowerCase())));

    let view = "";
    let closed = false;
    let retry = 0;
    // Paints can arrive before Open returns the view's ID. They wait here.
    let early: Paint[] = [];
    // Paints that arrive within one frame are written together and acknowledged together.
    let queued: Uint8Array[] = [];
    let paintFrame = 0;
    const flush = () => {
      paintFrame = 0;
      if (closed || queued.length === 0) return;
      const bytes = joined(queued);
      queued = [];
      // Telling Go what has been drawn is what lets a fast program keep going
      // without flooding the window.
      term.write(bytes, () => void Screens.Shown(view, bytes.length));
    };
    const show = (paint: Paint) => {
      queued.push(bytesOf(paint.data));
      if (!paintFrame) paintFrame = requestAnimationFrame(flush);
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
        // A session that waits on a prompt of its own is answered here, and the message box is off until then.
        if (focused && answering) term.focus();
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
    let resizeFrame = 0;
    const observer = new ResizeObserver(() => {
      cancelAnimationFrame(resizeFrame);
      resizeFrame = requestAnimationFrame(() => fit.fit());
    });
    observer.observe(host.current!);

    return () => {
      closed = true;
      clearTimeout(retry);
      cancelAnimationFrame(paintFrame);
      cancelAnimationFrame(resizeFrame);
      observer.disconnect();
      offPaint();
      offEnd();
      offMatches.dispose();
      typed.dispose();
      typedBytes.dispose();
      resized.dispose();
      if (view) void Screens.Close(view);
      term.dispose();
      terminal.current = null;
      search.current = null;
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

  // When the session starts to wait on a prompt of its own, the message box goes off and the screen takes over the typing.
  // It takes the focus only from that box or from nowhere, never from a dialog or another control.
  useEffect(() => {
    if (!focused || !answering) return;
    const from = document.activeElement;
    const box = host.current?.closest(".pane")?.querySelector(".composer");
    if (!from || from === document.body || box?.contains(from)) terminal.current?.focus();
  }, [focused, answering]);

  // Find in Session opens in the pane that has the focus. Asking again while it is open brings it back to the field.
  useEffect(() => {
    if (!focused) return;
    const onFind = () => setFinding((now) => ({ nonce: (now?.nonce ?? 0) + 1, query: now?.query ?? "" }));
    window.addEventListener("relay:find", onFind);
    return () => window.removeEventListener("relay:find", onFind);
  }, [focused]);

  const closeFind = () => {
    setFinding(null);
    setMatches({ index: -1, count: 0 });
    search.current?.clearDecorations();
    terminal.current?.focus();
  };

  return (
    <div className="screen">
      <div ref={host} role="group" aria-label="Session screen" />
      {finding && focused && (
        <Finder
          nonce={finding.nonce}
          query={finding.query}
          matches={matches}
          onQuery={(query) => {
            setFinding({ nonce: finding.nonce, query });
            if (query) search.current?.findNext(query, { ...findStyle(), incremental: true });
            else search.current?.clearDecorations();
          }}
          onStep={(forward) => {
            if (!finding.query) return;
            if (forward) search.current?.findNext(finding.query, findStyle());
            else search.current?.findPrevious(finding.query, findStyle());
          }}
          onClose={closeFind}
        />
      )}
    </div>
  );
}

// Finder is the find bar over a session's screen. Enter and the down arrow go to the next match,
// Shift+Enter and the up arrow to the previous one, and Escape closes it.
function Finder({ nonce, query, matches, onQuery, onStep, onClose }: { nonce: number; query: string; matches: Matches; onQuery: (query: string) => void; onStep: (forward: boolean) => void; onClose: () => void }) {
  const field = useRef<HTMLInputElement>(null);
  useEffect(() => {
    field.current?.focus();
    field.current?.select();
  }, [nonce]);
  const tally = !query ? "" : matches.count === 0 ? "No matches" : matches.index < 0 ? "Many matches" : `${matches.index + 1} of ${matches.count}`;
  function onKeyDown(event: ReactKeyboardEvent<HTMLInputElement>) {
    if (event.key === "Escape") {
      event.preventDefault();
      onClose();
    } else if (event.key === "Enter") {
      event.preventDefault();
      onStep(!event.shiftKey);
    } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      onStep(event.key === "ArrowDown");
    }
  }
  return (
    <form className="find" role="search" aria-label="Find in session" onSubmit={(event) => event.preventDefault()}>
      <input type="text" name="find" aria-label="Find in session" placeholder="Find in session" autoComplete="off" spellCheck={false} value={query} onChange={(event) => onQuery(event.target.value)} onKeyDown={onKeyDown} />
      <span className="count" aria-live="polite">
        {tally}
      </span>
      <button type="button" className="mini" aria-label="Previous match" title="Previous match (Shift+Enter)" onClick={() => onStep(false)}>
        <Icon name="up" />
      </button>
      <button type="button" className="mini" aria-label="Next match" title="Next match (Enter)" onClick={() => onStep(true)}>
        <Icon name="down" />
      </button>
      <button type="button" className="mini" aria-label="Close find" title="Close (Escape)" onClick={onClose}>
        <Icon name="x" />
      </button>
    </form>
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
        <>
          <Screen key={session.terminal + ":" + ended} session={session.id} theme={s.theme} focused={focused} parked={session.parked} answering={session.status === "blocked"} onEnded={() => setEnded((n) => n + 1)} />
          <p className="screenhint">Answers to {providerName(s, session.provider)}&rsquo;s own prompts are typed into the session screen.</p>
        </>
      ) : (
        <Gone s={s} session={session} />
      )}
      <LimitNotice s={s} session={session} open={open} />
      <Composer s={s} session={session} focused={focused} open={open} />
    </section>
  );
}
