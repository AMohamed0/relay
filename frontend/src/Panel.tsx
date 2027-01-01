// A command screen of the provider's own program, drawn as Relay's own panel
// over the message box. The program runs hidden: Go reads its screen and tells
// what it asks or says, and what the person clicks here goes back to it. A
// click holds for the page it was made on, and nothing is sent without one.
import { Fragment, useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import type { KeyboardEvent, RefObject } from "react";
import { Chats } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Choice, Line } from "../bindings/github.com/AMohamed0/relay/internal/screen";
import { useCommandPanel } from "./conversation";
import type { Conversation } from "./conversation";
import { Icon } from "./icons";
import { message } from "./state";
import "./panel.css";

// Lines draws text the program laid out itself. Columns keep their even
// letters, and text that only runs on is drawn like Relay's own.
export function Lines({ lines }: { lines: Line[] }) {
  const columns = lines.some((line) => /\S {2,}\S|[─-╿▀-▟]/.test(line?.map((span) => span.text).join("") ?? ""));
  return (
    <div className={columns ? "lines" : "lines prose"}>
      {lines.map((line, i) => (
        <div key={i} className={line?.some((span) => span.at) ? "at" : undefined}>
          {line?.map((span, j) => (
            <span key={j} className={[span.tone, span.strong && "strong", span.dim && "dim"].filter(Boolean).join(" ") || undefined}>{span.text}</span>
          ))}
          {!line?.some((span) => span.text) && "\u00a0"}
        </div>
      ))}
    </div>
  );
}

const none: Choice[] = [];
// Keys that a list, the tabs or the panel's own close button stand for.
const covered = new Set(["enter", "space", "up", "down", "esc"]);
const names: Record<string, string> = { enter: "↵", up: "↑", down: "↓", left: "←", right: "→", pgup: "Page Up", pgdn: "Page Down" };

export function CommandPanel({ conversation, view, provider, field }: { conversation: Conversation; view: string; provider: string; field: RefObject<HTMLTextAreaElement | null> }) {
  const panel = useCommandPanel(conversation);
  const page = panel?.page ?? null;
  const root = useRef<HTMLDivElement>(null);
  const writing = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLUListElement>(null);
  const id = useId();
  const [active, setActive] = useState(0);
  const [text, setText] = useState("");
  const [problem, setProblem] = useState("");
  const [late, setLate] = useState(false);
  // What the list is to be narrowed to, while the program is still told of it,
  // and whether Enter was pressed before it had caught up.
  const wanted = useRef<string | null>(null);
  const [entered, setEntered] = useState(false);
  const options = page?.options ?? none;
  const latest = useRef("");
  latest.current = page?.id ?? "";
  const command = panel?.command ?? "";
  const typed = !!page && (!!page.input || !!page.search);

  // A command that answers at once shows no waiting line.
  useEffect(() => {
    setLate(false);
    if (!panel?.waiting) return;
    const timer = window.setTimeout(() => setLate(true), 250);
    return () => clearTimeout(timer);
  }, [command, panel?.waiting]);

  // The program's own mark says where a new page begins. After that the
  // highlight is the person's, and the program hears of it with the pick.
  useLayoutEffect(() => {
    setActive(Math.max(0, options.findIndex((one) => one.at)));
    setProblem("");
  }, [page?.id]);
  useEffect(() => {
    setText(page?.input?.value ?? page?.query ?? "");
    setEntered(false);
  }, [command, page?.title, page?.input?.label, page?.search]);
  useEffect(() => {
    if (!entered || !page || (page?.query ?? "") !== text) return;
    setEntered(false);
    pick(options.find((one) => one.at) ?? options[0]);
  }, [entered, page]);

  // The keys belong to the panel while it is open, and to the box after it.
  const open = !!page || late;
  useEffect(() => {
    if (!open) return;
    return () => { field.current?.focus(); };
  }, [open]);
  useEffect(() => {
    if (!open) return;
    (writing.current ?? root.current)?.focus();
  }, [open, page?.title, typed]);
  useEffect(() => {
    list.current?.querySelector("[aria-selected=true]")?.scrollIntoView({ block: "nearest" });
  }, [active, page?.id]);

  if (!panel || !open) return null;

  const send = (kind: string, name = "", value = "", enter = false, place = 0) => {
    setProblem("");
    void Chats.Press(view, { kind, page: page?.id ?? "", name, text: value, enter, place }).catch((error) => setProblem(message(error)));
  };
  const close = () => send("close");
  // A key may be about a line of the list. It is the one the person marked.
  const press = (name: string) => { const one = options[active]; send("key", name, one?.label ?? "", false, one ? active + 1 : 0); };
  const pick = (one: Choice | undefined) => { if (one) send("pick", one.label, "", false, options.indexOf(one) + 1); };
  // Letters are passed on one after another, and those typed meanwhile together.
  const narrow = async (value: string) => {
    setText(value);
    setProblem("");
    const busy = wanted.current !== null;
    wanted.current = value;
    if (busy) return;
    try {
      for (let sent: string | null = null; sent !== wanted.current; ) {
        sent = wanted.current;
        await Chats.Press(view, { kind: "write", page: latest.current, text: sent ?? "" });
      }
    } catch (error) {
      setEntered(false);
      setProblem(message(error));
    }
    wanted.current = null;
  };
  const has = (name: string) => !!page?.keys?.some((key) => key.name === name);
  const step = (by: number) => {
    const next = active + by;
    if (next < 0 && page?.above) return send("key", "less");
    if (next >= options.length && page?.below) return send("key", "more");
    setActive((next + options.length) % options.length);
  };
  const turn = (by: number) => {
    const tabs = page?.tabs ?? [];
    const next = tabs[tabs.findIndex((tab) => tab.on) + by];
    if (next) send("tab", next.label);
  };

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.nativeEvent.isComposing || event.keyCode === 229 || event.metaKey) return;
    const inField = event.target === writing.current;
    const onButton = event.target instanceof HTMLButtonElement;
    const done = () => { event.preventDefault(); event.stopPropagation(); };
    if (event.ctrlKey || event.altKey) {
      const name = (event.ctrlKey ? "ctrl+" : "option+") + event.key.toLowerCase();
      if (has(name)) { press(name); done(); }
      return;
    }
    switch (event.key) {
      case "Escape":
        if (page) send("key", "esc");
        else close();
        return done();
      case "ArrowUp":
      case "ArrowDown": {
        const by = event.key === "ArrowDown" ? 1 : -1;
        if (options.length) step(by);
        else if (has(by > 0 ? "down" : "up")) send("key", by > 0 ? "down" : "up");
        else return;
        return done();
      }
      case "ArrowLeft":
      case "ArrowRight": {
        if (inField && text) return;
        const by = event.key === "ArrowRight" ? 1 : -1;
        if (page?.tabs?.length) turn(by);
        else if (has(by > 0 ? "right" : "left")) send("key", by > 0 ? "right" : "left");
        else return;
        return done();
      }
      case "Enter":
        if (onButton) return;
        if (page?.input && inField) send("write", "", text, true);
        else if (page?.search && (page.query ?? "") !== text) setEntered(true);
        else if (options.length) pick(options[active]);
        else if (has("enter")) send("key", "enter");
        return done();
      case " ":
        if (inField || onButton) return;
        if (options[active]?.check) pick(options[active]);
        else if (has("space")) press("space");
        return done();
    }
    if (inField || event.key.length !== 1) return;
    const numbered = options.find((one) => one.letter === event.key || (options.length < 10 && String(one.number) === event.key));
    if (numbered) { pick(numbered); return done(); }
    if (page?.search) return writing.current?.focus();
    if (has(event.key)) { press(event.key); done(); }
  }

  const extra = page?.keys?.filter((key) => (page.plain && key.name !== "esc" ? true : !covered.has(key.name) || (key.name === "enter" && !options.length && !page.input) || (key.name === "space" && !options.some((one) => one.check)))) ?? [];
  const back = page?.keys?.find((key) => key.name === "esc")?.label ?? "Close";
  return (
    <div ref={root} className="slash command" role="dialog" aria-label={page?.title || command} tabIndex={-1} onKeyDown={onKeyDown}>
      <header>
        <h3>{page?.title || (panel.waiting ? "Opening " + command : command)}</h3>
        <code>{command}</code>
        <button type="button" className="mini" title={"Close " + command} aria-label={"Close " + command} onClick={close}><Icon name="x" /></button>
      </header>
      {!page && <p className="noresults" role="status">{panel.note || "Waiting for " + provider + "…"}</p>}
      {!!page?.tabs?.length && (
        <div className="tabs" role="tablist">
          {page.tabs.map((tab) => (
            <button type="button" role="tab" key={tab.label} aria-selected={!!tab.on} tabIndex={tab.on ? 0 : -1} onClick={() => { if (!tab.on) send("tab", tab.label); }}>{tab.label}</button>
          ))}
        </div>
      )}
      {!!page?.lead?.length && <Lines lines={page.lead} />}
      {page && typed && (
        <label className="write">
          {page.input && page.input.label && page.input.label !== page.title && <span>{page.input.label}</span>}
          <input ref={writing} type="text" autoComplete="off" spellCheck={false} value={text} aria-label={page.input?.label || page.search || "Filter"} placeholder={page.search || ""}
            aria-controls={options.length ? id : undefined}
            onChange={(event) => { if (page.search) void narrow(event.target.value); else setText(event.target.value); }} />
        </label>
      )}
      {!!options.length && (
        <>
          {page?.above && <button type="button" className="more" onClick={() => send("key", "less")}>Show earlier</button>}
          <ul ref={list} id={id} role="listbox" aria-label={page?.title || command}>
            {options.map((one, i) => (
              <Fragment key={i + one.label}>
                {one.group && one.group !== options[i - 1]?.group && <li role="presentation" className="group">{one.group}</li>}
                <li role="option" aria-selected={i === active} aria-checked={one.check ? one.check === "on" : undefined} className={i === active ? "on" : undefined} onMouseMove={() => setActive(i)} onClick={() => pick(one)}>
                  {one.check && <i className={"box " + one.check} aria-hidden="true">{one.check === "on" && <Icon name="check" />}</i>}
                  <span className="what"><b>{one.label}</b>{one.note && <span>{one.note}</span>}</span>
                  {one.current && <small>Current</small>}
                </li>
              </Fragment>
            ))}
          </ul>
          {page?.below && <button type="button" className="more" onClick={() => send("key", "more")}>Show more</button>}
        </>
      )}
      {!!page?.text?.length && <Lines lines={page.text} />}
      {problem && <p className="problem" role="alert">{problem}</p>}
      {page && (
        <footer>
          {extra.map((key) => <button type="button" key={key.name} onClick={() => press(key.name)}>{key.label}<kbd>{names[key.name] ?? key.name}</kbd></button>)}
          {page.input && <button type="button" className="solid" onClick={() => send("write", "", text, true)}>Continue<kbd>↵</kbd></button>}
          <button type="button" className="back" onClick={() => send("key", "esc")}>{back}<kbd>esc</kbd></button>
        </footer>
      )}
    </div>
  );
}
