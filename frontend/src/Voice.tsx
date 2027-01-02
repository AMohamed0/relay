// Voice dictation into the message box. The Go Voice service has Claude Code
// listen, or macOS when that cannot. What is heard is written into the box as
// it is spoken, and nothing is ever sent for the person.
import { useEffect, useRef, useState } from "react";
import type { KeyboardEvent, RefObject } from "react";
import { Events } from "@wailsio/runtime";
import { RelayVoiceUpdated } from "../bindings/events";
import { Voice } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { VoiceEvent } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Icon } from "./icons";
import { message } from "./state";

// starting lasts until the microphone is open, and settling from the moment
// the person finishes until the last words are in.
type Phase = "" | "starting" | "listening" | "settling";

// span is where the words being spoken are in the box.
type Span = { from: number; to: number };

// unsure is how many of the last words are drawn fainter: the ones that are
// most often still corrected.
const unsure = 3;

// A hold of Space this long is a hold, and not a space.
const holdFor = 450;

// A dictation that was asked to finish has this long to say its last words.
const settleFor = 16000;

export function useVoice({ disabled, workspace = "", session = "", field, read, write, problem }: {
  disabled: boolean;
  workspace?: string;
  session?: string;
  field: RefObject<HTMLTextAreaElement | null>;
  // read and write are the text of the draft in the box.
  read: () => string;
  write: (text: string, kind?: string) => void;
  problem: (text: string) => void;
}) {
  const [phase, show] = useState<Phase>("");
  const [who, setWho] = useState({ by: "", note: "" });
  const [span, setSpan] = useState<Span>({ from: 0, to: 0 });
  const [since, setSince] = useState(0);
  const level = useRef(0);
  const now = useRef({ read, write, problem });
  now.current = { read, write, problem };
  // run is the dictation under way: the text around the words, and what was
  // last written. Its token is 0 until the service has given it one.
  const run = useRef<{ token: number; before: string; after: string; was: string; wrote: string; at: [number, number]; phase: Phase } | null>(null);
  const early = useRef<VoiceEvent[]>([]);
  const caret = useRef<[number, number] | null>(null);
  const hold = useRef<number | null>(null);
  const held = useRef(false);

  function move(next: Phase) {
    if (run.current) run.current.phase = next;
    show(next);
  }

  // leave ends the dictation on this side. from and to are the caret's place after it.
  function leave(from: number, to = from) {
    run.current = null;
    early.current = [];
    level.current = 0;
    caret.current = [from, to];
    show("");
  }

  function put(words: string) {
    const one = run.current!;
    const gap = words && one.before && !/\s$/.test(one.before) ? " " : "";
    const tail = words && one.after && !/^[\s.,;:!?)]/.test(one.after) ? " " : "";
    const from = one.before.length + gap.length;
    one.wrote = words ? one.before + gap + words + tail + one.after : one.was;
    now.current.write(one.wrote, "spoken " + one.token); // One dictation is one step for Undo.
    setSpan({ from, to: from + words.length });
    return words ? from + words.length : one.at[1];
  }

  function hear(data: VoiceEvent) {
    const one = run.current;
    if (!one || data.session !== one.token) return;
    if (now.current.read() !== one.wrote && one.wrote !== one.was) {
      // Something else changed the box, such as a message taken back into it.
      // What is there stays, and the words end here.
      void Voice.Stop().catch(() => undefined);
      return leave(now.current.read().length);
    }
    if (data.listening) {
      level.current = data.level ?? 0;
      if (one.phase === "starting") {
        setWho({ by: data.by ?? "", note: data.note ?? "" });
        setSince(Date.now());
        move("listening");
      }
      if (data.interim) put(data.interim);
      return;
    }
    const end = data.final ? put(data.final) : one.wrote === one.was ? one.at[1] : one.wrote.length - one.after.length;
    leave(end);
    if (data.error) now.current.problem(data.error);
  }
  const hearing = useRef(hear);
  hearing.current = hear;

  useEffect(() => Events.On(RelayVoiceUpdated, (event) => {
    const data = event.data as VoiceEvent | undefined;
    if (!data || !run.current) return;
    if (!run.current.token) early.current.push(data);
    else hearing.current(data);
  }), []);

  function start() {
    if (disabled || run.current) return;
    const box = field.current;
    const was = now.current.read();
    const from = box?.selectionStart ?? was.length;
    const to = box?.selectionEnd ?? was.length;
    const one = { token: 0, before: was.slice(0, from), after: was.slice(to), was, wrote: was, at: [from, to] as [number, number], phase: "starting" as Phase };
    run.current = one;
    early.current = [];
    setSpan({ from, to: from });
    setWho({ by: "", note: "" });
    show("starting");
    now.current.problem("");
    box?.focus();
    void (async () => {
      try {
        if (!(await Voice.Available())) throw new Error("Voice dictation works in Relay on a Mac.");
        if (run.current !== one) return;
        const token = await Voice.Start(navigator.language || "", workspace, session);
        if (run.current !== one) {
          void Voice.Stop().catch(() => undefined);
          return;
        }
        one.token = token;
        for (const event of early.current.splice(0)) hearing.current(event);
      } catch (error) {
        if (run.current !== one) return;
        leave(one.at[0], one.at[1]);
        now.current.problem(message(error));
      }
    })();
  }

  // finish keeps the words, once the last of them are in. Before the
  // microphone is open there are none.
  function finish() {
    const one = run.current;
    if (!one || one.phase === "settling") return;
    if (one.phase === "starting") return cancel();
    level.current = 0;
    move("settling");
    void Voice.Stop().catch(() => undefined);
    window.setTimeout(() => {
      if (run.current === one) leave(one.wrote.length - one.after.length);
    }, settleFor);
  }

  // cancel puts the box back as it was.
  function cancel() {
    const one = run.current;
    if (!one) return;
    if (one.wrote !== one.was) now.current.write(one.was, "spoken " + one.token);
    leave(one.at[0], one.at[1]);
    void Voice.Stop().catch(() => undefined);
  }

  function toggle() {
    if (run.current) finish();
    else start();
  }

  useEffect(() => {
    if (disabled) finish();
  }, [disabled]);

  // Leaving the chat keeps what was heard so far.
  useEffect(() => () => {
    if (hold.current !== null) window.clearTimeout(hold.current);
    hold.current = null;
    held.current = false;
    if (!run.current) return;
    run.current = null;
    void Voice.Stop().catch(() => undefined);
  }, []);

  useEffect(() => {
    const at = caret.current;
    const box = field.current;
    if (phase || !at || !box) return;
    caret.current = null;
    if (!document.activeElement || document.activeElement === document.body || box.form?.contains(document.activeElement)) box.focus();
    box.setSelectionRange(at[0], at[1]);
  }, [phase]);

  // key takes the keys while the person talks: Enter finishes, Esc cancels,
  // and no other key changes the box. It reports whether it took the key.
  function key(event: KeyboardEvent): boolean {
    if (!run.current || event.metaKey) return false;
    if (event.key === "Tab" && !event.ctrlKey && !event.altKey) return true;
    event.preventDefault();
    if (event.key === "Escape") cancel();
    else if (event.key === "Enter" || event.key === "F8" || event.key === "F5") finish();
    return true;
  }

  // press starts a hold of Space in a box with no text in it. It reports
  // whether the key belongs to a hold, and types nothing.
  function press(event: KeyboardEvent, empty: boolean): boolean {
    if (event.key !== " " || event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return false;
    if (hold.current !== null && event.repeat) {
      event.preventDefault();
      return true;
    }
    if (!empty || event.repeat || run.current || disabled) return false;
    hold.current = window.setTimeout(() => {
      hold.current = null;
      held.current = true;
      // The space that began the hold is taken out again.
      if (!now.current.read().trim()) now.current.write("");
      start();
    }, holdFor);
    return false;
  }

  function release() {
    if (hold.current !== null) window.clearTimeout(hold.current);
    hold.current = null;
    if (held.current) finish();
    held.current = false;
  }

  return { on: phase !== "", phase, ...who, span, since, level, start, finish, cancel, toggle, key, press, release };
}

type Dictating = ReturnType<typeof useVoice>;

// Spoken draws the box's text over the box while the person talks, so that
// the words that may still change can be fainter.
export function Spoken({ voice, text }: { voice: Dictating; text: string }) {
  const box = useRef<HTMLDivElement>(null);
  const end = useRef<HTMLElement>(null);
  const { from, to } = voice.span;
  useEffect(() => {
    const el = box.current;
    const mark = end.current;
    if (el && mark) el.scrollTop = mark.offsetTop + mark.offsetHeight - el.clientHeight;
  }, [text, voice.on]);
  if (!voice.on || (to === from && !text)) return null;
  const said = text.slice(from, to);
  const words = said.split(/(\s+)/);
  const sure = words.slice(0, Math.max(0, words.length - (unsure * 2 - 1))).join("");
  return (
    <div className="spoken" aria-hidden="true" ref={box}>
      {text.slice(0, from)}{sure}<i>{said.slice(sure.length)}</i><u ref={end} />{text.slice(to)}
    </div>
  );
}

// The wave has a bar for each moment, the newest at the right.
const barEvery = 50;
const barStep = 5;
const barWidth = 2.5;

function Wave({ level }: { level: RefObject<number> }) {
  const canvas = useRef<HTMLCanvasElement>(null);
  useEffect(() => {
    const el = canvas.current;
    if (!el) return;
    const ctx = el.getContext("2d");
    if (!ctx) return;
    const calm = window.matchMedia("(prefers-reduced-motion: reduce)");
    const past: number[] = [];
    let width = 0;
    let height = 0;
    let color = getComputedStyle(el).color;
    let beat = 0;
    let lastSample = 0;
    let raf = 0;

    const resize = () => {
      const rect = el.getBoundingClientRect();
      if (!rect.width || !rect.height) return;
      width = rect.width;
      height = rect.height;
      const scale = window.devicePixelRatio || 1;
      el.width = Math.round(width * scale);
      el.height = Math.round(height * scale);
      ctx.setTransform(scale, 0, 0, scale, 0, 0);
      color = getComputedStyle(el).color;
    };

    const paint = () => {
      if (!width || !height) return;
      ctx.clearRect(0, 0, width, height);
      ctx.fillStyle = color;
      const bars = Math.floor((width + barStep - barWidth) / barStep);
      const loud = Math.max(0, ...past.slice(-5));
      for (let i = 0; i < bars; i++) {
        const one = calm.matches ? (i < (loud / 8) * bars ? 4 : 0) : (past[past.length - bars + i] ?? 0);
        const tall = Math.max(barWidth, (one / 8) * height);
        ctx.globalAlpha = one ? (calm.matches ? 1 : 0.4 + (0.6 * (i + 1)) / bars) : 0.35;
        ctx.beginPath();
        ctx.roundRect(i * barStep, (height - tall) / 2, barWidth, tall, barWidth / 2);
        ctx.fill();
      }
    };

    const tick = (now: number) => {
      raf = requestAnimationFrame(tick);
      if (now - lastSample < barEvery) return;
      lastSample = now;
      past.push(level.current);
      if (past.length > 400) past.shift();
      // Without motion the bars stand still and fill with the loudness.
      if (calm.matches && beat++ % 5) return;
      paint();
    };

    resize();
    const observer = new ResizeObserver(resize);
    observer.observe(el);
    past.push(level.current);
    paint();
    raf = requestAnimationFrame(tick);
    return () => {
      cancelAnimationFrame(raf);
      observer.disconnect();
    };
  }, [level]);
  return <canvas ref={canvas} aria-hidden="true" />;
}

function Clock({ since }: { since: number }) {
  const [, tick] = useState(0);
  useEffect(() => {
    const timer = window.setInterval(() => tick((n) => n + 1), 250);
    return () => window.clearInterval(timer);
  }, []);
  const seconds = Math.max(0, Math.floor((Date.now() - since) / 1000));
  return <time>{Math.floor(seconds / 60)}:{String(seconds % 60).padStart(2, "0")}</time>;
}

// Hearing takes the place of the row under the message box while the person
// talks. height is that row's, so that the box does not move.
export function Hearing({ voice, height }: { voice: Dictating; height: number }) {
  const who = voice.by === "claude" ? "Claude Code" : voice.by === "apple" ? "Apple" : "";
  const state = voice.phase === "starting" ? "Starting…" : voice.phase === "settling" ? "Checking the words…" : (who || "Relay") + " is listening";
  return (
    <>
    <div className="between hearing" role="group" aria-label="Voice dictation" style={{ minHeight: height }} onKeyDown={(event) => {
      if (event.key === "Escape") voice.key(event);
    }}>
      <span className="who" role="status">{state}</span>
      <Wave level={voice.level} />
      {voice.phase === "listening" && <Clock since={voice.since} />}
      <button type="button" className="mini" title="Cancel (Esc)" aria-label="Cancel dictation" onClick={voice.cancel}><Icon name="x" /></button>
      <button type="button" className="solid send" title="Finish (Return)" aria-label="Finish dictation" disabled={voice.phase !== "listening"} onClick={voice.finish}><Icon name="check" width={2.2} /></button>
    </div>
    {voice.note && voice.phase !== "starting" && <small className="argument heardby">{voice.note}</small>}
    </>
  );
}
