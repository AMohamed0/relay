// How much the provider may do without asking, shown under the message box
// the way its own terminal shows it. Shift+Tab steps through the provider's
// own cycle, the line opens its list, and a mode in which the provider asks
// for nothing is entered only after the provider's own warning.
import { useEffect, useId, useRef, useState } from "react";
import type { KeyboardEvent } from "react";
import { Chats } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Mode } from "../bindings/github.com/AMohamed0/relay/internal/chat";
import { useOffered } from "./conversation";
import type { Conversation } from "./conversation";
import { message } from "./state";

export type { Mode };

// Claude Code asks once whether the person accepts bypass permissions, and
// keeps the answer. The other two ask every time.
const acceptedKey = "relay.modes.accepted.";
const remembers = (provider: string) => provider === "claude";

export function accepted(provider: string, mode: Mode): boolean {
  if (!mode.confirm) return true;
  if (!remembers(provider)) return false;
  try {
    return localStorage.getItem(acceptedKey + provider + "." + mode.id) === "yes";
  } catch {
    return false;
  }
}

export function accept(provider: string, mode: Mode) {
  if (!remembers(provider)) return;
  try {
    localStorage.setItem(acceptedKey + provider + "." + mode.id, "yes");
  } catch {
    // Storage failures must not prevent applying the accepted mode.
  }
}

// Warning is a provider's own question before a mode is entered, in its own words.
export function Warning({ mode, onAccept, onCancel }: { mode: Mode; onAccept: () => void; onCancel: () => void }) {
  const title = useId();
  const body = useId();
  const cancel = useRef<HTMLButtonElement>(null);
  useEffect(() => cancel.current?.focus(), []);
  const ask = mode.confirm!;
  return (
    <div className="slash modewarn" role="alertdialog" aria-labelledby={title} aria-describedby={body}
      onKeyDown={(event) => { if (event.key === "Escape") { event.stopPropagation(); onCancel(); } }}>
      <h3 id={title}>{ask.title}</h3>
      <div id={body}>
        {ask.body.split("\n\n").map((line) => <p key={line}>{line}</p>)}
      </div>
      <div className="row">
        <button type="button" className="line" ref={cancel} onClick={onCancel}>{ask.cancel}</button>
        <button type="button" className="line danger" onClick={onAccept}>{ask.accept}</button>
      </div>
    </div>
  );
}

type Box = {
  conversation: Conversation;
  view: string;
  provider: string;
  providerName?: string;
  field: React.RefObject<HTMLTextAreaElement | null>;
  disabled: boolean;
  problem: (text: string) => void;
  // placed is the text of the empty message box. A mode whose own line is
  // shown there is named by its label here, not said twice.
  placed?: string;
};

export function useModes({ conversation, view, provider, providerName, field, disabled, problem, placed }: Box) {
  const modes = useOffered(conversation);
  const [listed, setListed] = useState(false);
  const [asking, setAsking] = useState<Mode>();
  const [active, setActive] = useState(0);
  const id = useId();
  const options = modes?.options ?? [];
  const current = options.find((m) => m.id === modes?.current);

  useEffect(() => {
    if (!modes || disabled) { setListed(false); setAsking(undefined); }
  }, [modes, disabled]);

  async function change(mode: string) {
    problem("");
    try {
      await Chats.Mode(view, mode);
    } catch (error) {
      problem(message(error));
    }
  }

  // pick takes the person's choice. A mode with a warning waits for their answer to it.
  function pick(mode: string) {
    setListed(false);
    const wanted = options.find((m) => m.id === mode);
    if (wanted && !accepted(provider, wanted)) setAsking(wanted);
    else void change(mode);
    field.current?.focus();
  }

  function step() {
    const cycle = modes?.cycle ?? [];
    if (!cycle.length) return false;
    const at = cycle.indexOf(modes?.at || modes?.current || "");
    pick(cycle[(at + 1) % cycle.length]);
    return true;
  }

  function open() {
    setActive(Math.max(0, options.findIndex((m) => m.id === modes?.current)));
    setAsking(undefined);
    setListed(true);
  }

  function key(event: KeyboardEvent<HTMLElement>) {
    if (!modes || disabled) return false;
    if (asking && event.key === "Escape") setAsking(undefined);
    else if (listed && event.key === "Escape") setListed(false);
    else if (listed && options.length > 0 && (event.key === "ArrowUp" || event.key === "ArrowDown")) setActive((active + (event.key === "ArrowDown" ? 1 : -1) + options.length) % options.length);
    else if (listed && options.length > 0 && (event.key === "Enter" || event.key === "Tab") && !event.shiftKey) pick(options[active].id);
    else if (event.key === "Tab" && event.shiftKey && !event.altKey && !event.ctrlKey && !event.metaKey) { if (!step()) return false; }
    else return false;
    event.preventDefault();
    return true;
  }

  const menu = asking ? (
    <Warning mode={asking} onCancel={() => { setAsking(undefined); field.current?.focus(); }}
      onAccept={() => { accept(provider, asking); setAsking(undefined); void change(asking.id); field.current?.focus(); }} />
  ) : listed && (
    <div className="slash modes" onMouseDown={(event) => event.preventDefault()}>
      {modes?.title && <p className="modetitle">{modes.title}</p>}
      <ul id={id} role="listbox" aria-label={modes?.title || "Permission mode"}>
        {options.map((m, i) => (
          <li key={m.id} role="option" aria-selected={m.id === modes?.current} className={[i === active ? "on" : "", m.open ? "open" : ""].join(" ").trim() || undefined}
            onMouseMove={() => setActive(i)} onClick={() => pick(m.id)}>
            <b>{m.label}</b>
            <span>{m.description}</span>
            {m.id === modes?.current && <small>current</small>}
          </li>
        ))}
      </ul>
    </div>
  );

  const cycles = !!modes?.cycle?.length;
  // The terminals name the key beside what it steps through: the mode
  // itself, or the place in a cycle of its own, such as Codex's plan mode.
  const named = cycles && !!modes?.key && (modes.at ? !!modes.atLabel : true);
  const line = modes && current && (
    <button type="button" className={"modeline" + (current.open || modes.flag ? " open" : "")} disabled={disabled} aria-haspopup="listbox" aria-expanded={listed}
      title={cycles ? "Shift+Tab to cycle" : "Change what " + (providerName ?? provider) + " may do without asking"}
      onClick={() => (listed ? setListed(false) : open())} onKeyDown={key} onBlur={() => setListed(false)}>
      <span className="now">{(current.hint !== placed && current.hint) || current.label}</span>
      {modes.flag && <i className="flag">{modes.flag}</i>}
      {modes.atLabel && <i>{modes.atLabel}</i>}
      {named && <small>{modes.key}</small>}
    </button>
  );

  return { modes, line, menu, key, pick, blur: () => setListed(false) };
}
