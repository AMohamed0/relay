// What a provider asks the person, drawn where it was asked: an approval with
// one button for each answer, or a question with its choices. Relay sends back
// only what the person picks here, and never an answer of its own.
import { useContext, useEffect, useId, useRef, useState } from "react";
import type { FormEvent, KeyboardEvent } from "react";
import { Chats } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Icon } from "./icons";
import { Markdown } from "./Markdown";
import { Diff } from "./ChatItems";
import { message } from "./state";
import { Finding, Viewing } from "./conversation";
import type { Ask, Item, Option } from "./conversation";

// heading leads with who asks: "Claude Code asks before running".
function heading(name: string, title: string): string {
  return title ? name + " " + title[0].toLowerCase() + title.slice(1) : name + " asks";
}

// useAnswer sends one answer and says what went wrong. The card stays off until the provider
// takes the answer, which folds the card, or turns it down.
export function useAnswer(item: Item) {
  const { view, refusals } = useContext(Viewing);
  const [sending, setSending] = useState(false);
  const [problem, setProblem] = useState("");
  useEffect(() => setSending(false), [refusals, view]);
  async function send(option: string, answers: Record<string, string[]>, text: string) {
    setSending(true);
    setProblem("");
    try {
      await Chats.Answer(view, item.id, option, answers, text);
    } catch (error) {
      setProblem(message(error));
      setSending(false);
    }
  }
  return { send, problem, off: sending || !view };
}

function Problem({ text }: { text: string }) {
  if (!text) return null;
  return (
    <p className="problem" role="alert">
      {text}
    </p>
  );
}

// An approval reads as the provider's own terminal words it: what is asked
// about, the question, and the answers in the provider's order. The answers
// are numbered where the terminal numbers them, and a number key picks one,
// Enter the one the terminal would, and Esc the no. What the person writes
// goes with their answer: with a no, it is the reason.
// moveFocus moves keyboard focus to the next or previous enabled control inside root.
function moveFocus(root: HTMLElement | null, delta: number): HTMLElement | null {
  if (!root) return null;
  const items = Array.from(root.querySelectorAll<HTMLElement>("button:not(:disabled), input:not(:disabled), textarea:not(:disabled), select:not(:disabled)"));
  if (!items.length) return null;
  const current = items.indexOf(document.activeElement as HTMLElement);
  const next = current < 0 ? (delta > 0 ? 0 : items.length - 1) : (current + delta + items.length) % items.length;
  items[next].focus();
  return items[next];
}

// useAskArrowFocus lets ArrowDown/ArrowUp jump directly into the latest open ask card
// of the session the person is in, never one beside it in split view,
// when the person is not typing in a field or working inside a modal dialog.
// An empty composer textarea with no open popup also hands ArrowDown/ArrowUp to the ask card.
function useAskArrowFocus(rootRef: { current: HTMLElement | null }, off: boolean, selectRadio: boolean) {
  useEffect(() => {
    if (off) return;
    function onWindowKey(event: globalThis.KeyboardEvent) {
      if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return;
      if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
      const root = rootRef.current;
      if (!root) return;
      const target = event.target;
      if (target instanceof Node && root.contains(target)) return;
      if (target instanceof HTMLElement) {
        if (target.closest("[role='dialog'], [role='alertdialog'], input, select, [contenteditable='true']")) return;
        const area = target.closest("textarea");
        if (area) {
          if (area.value !== "" || area.closest(".composer")?.querySelector(".slash")) return;
        }
      }
      const pane = target instanceof HTMLElement ? target.closest(".pane") : null;
      const openAsks = (pane ?? document).querySelectorAll(".chat .item.ask:not(.answered) .approval");
      if (openAsks.length === 0 || openAsks[openAsks.length - 1] !== root) return;
      const moved = moveFocus(root, event.key === "ArrowDown" ? 1 : -1);
      if (selectRadio && moved instanceof HTMLInputElement && moved.type === "radio") moved.click();
      event.preventDefault();
      event.stopPropagation();
    }
    window.addEventListener("keydown", onWindowKey, true);
    return () => window.removeEventListener("keydown", onWindowKey, true);
  }, [rootRef, off, selectRadio]);
}

function Permission({ item, ask }: { item: Item; ask: Ask }) {
  const { name } = useContext(Viewing);
  const { send, problem, off } = useAnswer(item);
  const [text, setText] = useState("");
  const rootRef = useRef<HTMLElement>(null);
  const title = heading(name, ask.title);
  const plan = /\bplan\b/i.test(ask.title);
  const listed = !!ask.prompt;
  // Going on without a setup that failed is no "no", so Esc does not pick it.
  const no = ask.kind === "question" ? undefined : [...ask.options].reverse().find((option: Option) => option.style === "deny");
  const usual = ask.options.find((option: Option) => option.default);
  const answer = (option: Option) => void send(option.id, {}, text.trim());
  useAskArrowFocus(rootRef, off, false);

  function onKeyDown(event: KeyboardEvent<HTMLElement>) {
    if (off || event.metaKey || event.ctrlKey || event.altKey) return;
    const writing = event.target instanceof HTMLInputElement;
    if (event.key === "ArrowDown" || (!writing && event.key === "ArrowRight")) {
      moveFocus(rootRef.current, 1);
      event.preventDefault();
      event.stopPropagation();
      return;
    }
    if (event.key === "ArrowUp" || (!writing && event.key === "ArrowLeft")) {
      moveFocus(rootRef.current, -1);
      event.preventDefault();
      event.stopPropagation();
      return;
    }
    if (event.key === "Escape" && no) {
      void send(no.id, {}, "");
      event.preventDefault();
      event.stopPropagation();
      return;
    }
    if (!listed) return;
    // A number picks the answer in that place, and a letter the answer the
    // provider's terminal gives that letter.
    const picked = writing ? undefined : /^[1-9]$/.test(event.key) ? ask.options[Number(event.key) - 1] : ask.options.find((option: Option) => option.key && option.key === event.key);
    if (picked) answer(picked);
    else if (event.key === "Enter" && writing && no && text.trim()) answer(no);
    else if (event.key === "Enter" && !writing && !(event.target instanceof HTMLButtonElement) && usual) answer(usual);
    else return;
    event.preventDefault();
    event.stopPropagation();
  }

  return (
    <section ref={rootRef} className={listed ? "callout approval listed" : "callout approval"} aria-label={title} tabIndex={-1} onKeyDown={onKeyDown}>
      <h4>{title}</h4>
      {ask.heading && <p className="askhead">{ask.heading}</p>}
      {ask.detail && (plan ? <Markdown text={ask.detail} /> : <code>{ask.detail}</code>)}
      {ask.diff && <div className="askdiff"><Diff text={ask.diff} /></div>}
      {ask.note && <p className="asknote">{ask.note}</p>}
      {ask.prompt && <p className="askprompt">{ask.prompt}</p>}
      <div className={listed ? "answers" : "buttons"} role={listed ? "group" : undefined} aria-label={listed ? ask.prompt : undefined}>
        {ask.options.map((option: Option) => (
          <button type="button" key={option.id} data-option={option.id} className={listed ? (option.default ? "line usual" : "line") : option.style === "allow" ? "solid" : "line"} title={listed ? undefined : option.hint || undefined} disabled={off} onClick={() => answer(option)}>
            <span>{option.label}{option.key && <kbd> ({option.key})</kbd>}</span>
            {listed && option.hint && <small>{option.hint}</small>}
          </button>
        ))}
      </div>
      {ask.reason && (
        <input className="askreason" value={text} placeholder={ask.reason} aria-label={ask.reason} disabled={off} autoComplete="off" onChange={(event) => setText(event.target.value)} />
      )}
      <Problem text={problem} />
    </section>
  );
}

function Question({ item, ask }: { item: Item; ask: Ask }) {
  const { name } = useContext(Viewing);
  const { send, problem, off } = useAnswer(item);
  // picked holds the labels chosen for each question, by the question's ID.
  const [picked, setPicked] = useState<Record<string, string[]>>({});
  const [other, setOther] = useState("");
  const formRef = useRef<HTMLFormElement>(null);
  const form = useId();
  const title = heading(name, ask.title);
  // free is the question answered in words alone. It is asked by the text box, which every question card has.
  const free = ask.questions.find((question) => !question.options?.length);
  const freeAsked = free?.header || free?.text ? free : undefined;
  const ready = other.trim() !== "" || Object.values(picked).some((labels) => labels.length > 0);
  useAskArrowFocus(formRef, off, true);

  function pick(question: string, label: string, many: boolean, on: boolean) {
    setPicked((now) => {
      const before = now[question] ?? [];
      const next = many ? (on ? [...before, label] : before.filter((one) => one !== label)) : [label];
      return { ...now, [question]: next };
    });
  }
  function submit(event?: FormEvent) {
    event?.preventDefault();
    if (!ready || off) return;
    const answers = Object.fromEntries(Object.entries(picked).filter(([, labels]) => labels.length > 0));
    void send("", answers, other.trim());
  }

  function onKeyDown(event: KeyboardEvent<HTMLFormElement>) {
    if (off || event.metaKey || event.ctrlKey || event.altKey) return;
    const target = event.target;
    const typing = target instanceof HTMLInputElement && target.type === "text";
    if (event.key === "ArrowDown" || (!typing && event.key === "ArrowRight")) {
      const next = moveFocus(formRef.current, 1);
      if (next instanceof HTMLInputElement && next.type === "radio") next.click();
      event.preventDefault();
      event.stopPropagation();
      return;
    }
    if (event.key === "ArrowUp" || (!typing && event.key === "ArrowLeft")) {
      const prev = moveFocus(formRef.current, -1);
      if (prev instanceof HTMLInputElement && prev.type === "radio") prev.click();
      event.preventDefault();
      event.stopPropagation();
      return;
    }
    if (event.key === "Escape") {
      void send("deny", {}, "");
      event.preventDefault();
      event.stopPropagation();
      return;
    }
    if (!typing && /^[1-9]$/.test(event.key) && ask.questions.length === 1) {
      const q = ask.questions[0];
      const opt = q.options[Number(event.key) - 1];
      if (opt) {
        const current = picked[q.id] ?? [];
        pick(q.id, opt.label, q.many, !current.includes(opt.label));
        event.preventDefault();
        event.stopPropagation();
      }
      return;
    }
    if (event.key === "Enter" && target instanceof HTMLInputElement && (target.type === "radio" || target.type === "checkbox")) {
      if (ready) {
        submit();
        event.preventDefault();
        event.stopPropagation();
      }
    }
  }

  return (
    <form ref={formRef} className="callout approval" aria-label={title} tabIndex={-1} onKeyDown={onKeyDown} onSubmit={submit}>
      <h4>{title}</h4>
      {ask.questions.filter((question) => question !== free).map((question) => (
        <fieldset key={question.id} disabled={off}>
          <legend>
            {question.header && <span className="chip">{question.header}</span>}
            {question.text}
          </legend>
          {question.options.map((option) => (
            <label className="pick" key={option.id}>
              <input
                type={question.many ? "checkbox" : "radio"}
                name={form + question.id}
                data-option={option.id}
                checked={(picked[question.id] ?? []).includes(option.label)}
                onChange={(event) => pick(question.id, option.label, question.many, event.target.checked)}
              />
              <span>
                {option.label}
                {option.hint && <small>{option.hint}</small>}
              </span>
            </label>
          ))}
        </fieldset>
      ))}
      <label className={freeAsked ? "other asked" : "other"}>
        {freeAsked ? (
          <span className="freeask">
            {freeAsked.header && <span className="chip">{freeAsked.header}</span>}
            {freeAsked.text}
          </span>
        ) : (
          "Something else"
        )}
        <input type="text" name="other" autoComplete="off" value={other} disabled={off} onChange={(event) => setOther(event.target.value)} />
      </label>
      <div className="buttons">
        <button type="submit" className="solid" disabled={off || !ready}>
          Send answer
        </button>
        <button type="button" className="line" data-option="deny" disabled={off} onClick={() => void send("deny", {}, "")}>
          Skip
        </button>
      </div>
      <Problem text={problem} />
    </form>
  );
}

// Answered is an ask the person has dealt with: one quiet line with what they chose and what it was about.
// A plan, or anything longer than the line, opens to be read again.
function Answered({ ask }: { ask: Ask }) {
  const [open, setOpen] = useState(false);
  const query = useContext(Finding);
  const detail = ask.detail.trim();
  const firstLine = detail.split("\n", 1)[0];
  const plan = /\bplan\b/i.test(ask.title);
  const more = plan || detail.includes("\n") || detail.length > 96;
  const shown = more && (open || (query !== "" && detail.toLowerCase().includes(query)));
  const first = more && firstLine.length > 160 ? firstLine.slice(0, 160) + "…" : firstLine;
  const line = (
    <span className="foldtext">
      <b>{ask.answer}</b>
      {first && (plan || ask.kind === "question" ? <span className="about">{first}</span> : <code className="about">{first}</code>)}
    </span>
  );
  if (!more) return <div className="fold">{line}</div>;
  return (
    <>
      <button type="button" className="fold" aria-expanded={shown} onClick={() => setOpen(!shown)}>
        {line}
        <Icon name="right" className="icon chev" />
      </button>
      {shown && <div className="aside">{plan ? <Markdown text={detail} /> : <pre className="code">{detail}</pre>}</div>}
    </>
  );
}

export function AskCard({ item, ask }: { item: Item; ask: Ask }) {
  if (ask.answer) return <Answered ask={ask} />;
  // A question with answers of its own and nothing else to fill in, as a setup that failed asks, takes one of those answers only.
  const choice = ask.options.length > 0 && ask.questions.length === 0;
  return ask.kind === "question" && !choice ? <Question item={item} ask={ask} /> : <Permission item={item} ask={ask} />;
}
