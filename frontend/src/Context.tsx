// The context meter by the message box. It keeps the provider's own words, and opens a panel that
// says how much of the context window is in use and what fills it.
import { useEffect, useId, useRef, useState } from "react";
import type { Context } from "../bindings/github.com/AMohamed0/relay/internal/chat";

const colours = ["var(--blue)", "var(--orange)", "var(--green)", "var(--purple)", "var(--red)", "var(--muted)", "var(--accent)"];

function tokens(count: number): string {
  if (count < 1000) return String(count);
  if (count < 999_950) return (count / 1000).toFixed(1).replace(/\.0$/, "") + "K";
  return (count / 1_000_000).toFixed(1).replace(/\.0$/, "") + "M";
}

function share(count: number, size: number): string {
  const percent = (count * 100) / size;
  return percent > 0 && percent < 0.1 ? "<0.1%" : percent.toFixed(1) + "%";
}

export function ContextMeter({ meter, context }: { meter: string; context?: Context | null }) {
  // The panel is shown while the pointer is on it, or kept open by a click.
  const [over, setOver] = useState(false);
  const [kept, setKept] = useState(false);
  const wait = useRef(0);
  const box = useRef<HTMLDivElement>(null);
  const panel = useId();
  const open = !!context && (over || kept);
  function hover(on: boolean) {
    window.clearTimeout(wait.current);
    wait.current = window.setTimeout(() => setOver(on), on ? 150 : 200);
  }
  useEffect(() => () => window.clearTimeout(wait.current), []);
  useEffect(() => {
    if (!open) return;
    const close = () => {
      window.clearTimeout(wait.current);
      setOver(false);
      setKept(false);
    };
    const key = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      // Escape in the message box stops the turn. The one that closes a panel somebody opened does not.
      if (kept) {
        event.preventDefault();
        event.stopPropagation();
      }
      close();
    };
    const press = (event: PointerEvent) => {
      if (!box.current?.contains(event.target as Node)) close();
    };
    document.addEventListener("keydown", key, true);
    document.addEventListener("pointerdown", press, true);
    return () => {
      document.removeEventListener("keydown", key, true);
      document.removeEventListener("pointerdown", press, true);
    };
  }, [open, kept]);
  if (!context) return <span className="around left">{meter}</span>;
  return (
    <div className="contextmeter" ref={box} onMouseEnter={() => hover(true)} onMouseLeave={() => hover(false)}>
      <button type="button" className="around left" aria-expanded={open} aria-controls={open ? panel : undefined} onClick={() => { setKept(!kept); if (kept) setOver(false); }}>
        {meter}
      </button>
      {open && <Use id={panel} context={context} />}
    </div>
  );
}

function Use({ id, context }: { id: string; context: Context }) {
  const { used, size = 0, held = 0 } = context;
  const parts = [...(context.parts ?? [])].sort((a, b) => b.tokens - a.tokens).map((part, at) => ({ ...part, colour: colours[at % colours.length] }));
  const bars = parts.length ? parts : [{ name: "Used", tokens: used, colour: colours[0] }];
  const row = (name: string, count: number, look: { className?: string; background?: string }, className?: string) => (
    <div key={name} className={className}>
      <dt><i className={look.className} style={{ background: look.background }} />{name}</dt>
      <dd>{tokens(count)}</dd>
      {size > 0 && <dd>{share(count, size)}</dd>}
    </div>
  );
  return (
    <div className="contextuse" id={id} role="group" aria-label="Context usage">
      <p className="top">
        <b>{size > 0 ? context.left + "% left" : tokens(used) + " used"}</b>
        {size > 0 && <span>{tokens(used)} of {tokens(size)} used</span>}
      </p>
      {size > 0 && (
        <div className="fill" aria-hidden="true">
          {bars.map((part) => <i key={part.name} style={{ width: (part.tokens * 100) / size + "%", background: part.colour }} />)}
          {held > 0 && <i className="held" style={{ width: (held * 100) / size + "%" }} />}
        </div>
      )}
      <dl>
        {bars.map((part) => row(part.name, part.tokens, { background: part.colour }))}
        {held > 0 && row("Held for auto-compact", held, { className: "held" })}
        {size > 0 && row("Free", Math.max(0, size - used - held), { background: "var(--bar)" }, "free")}
      </dl>
      {context.note && <p className="note">{context.note}</p>}
    </div>
  );
}
