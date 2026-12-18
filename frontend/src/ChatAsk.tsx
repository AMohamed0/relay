// What a provider asks the person, drawn where it was asked: an approval with
// one button for each answer, or a question with its choices. Relay sends back
// only what the person picks here, and never an answer of its own.
import { useContext, useEffect, useId, useState } from "react";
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
function useAnswer(item: Item) {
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
function Permission({ item, ask }: { item: Item; ask: Ask }) {
  const { name } = useContext(Viewing);
  const { send, problem, off } = useAnswer(item);
  const [text, setText] = useState("");
  const title = heading(name, ask.title);
  const plan = /\bplan\b/i.test(ask.title);
  const listed = !!ask.prompt;
  const no = [...ask.options].reverse().find((option: Option) => option.style === "deny");
  const usual = ask.options.find((option: Option) => option.default);
  const answer = (option: Option) => void send(option.id, {}, text.trim());

  function onKeyDown(event: KeyboardEvent<HTMLElement>) {
    if (off || !listed || event.metaKey || event.ctrlKey || event.altKey) return;
    const writing = event.target instanceof HTMLInputElement;
    // A number picks the answer in that place, and a letter the answer the
    // provider's terminal gives that letter.
    const picked = writing ? undefined : /^[1-9]$/.test(event.key) ? ask.options[Number(event.key) - 1] : ask.options.find((option: Option) => option.key && option.key === event.key);
    if (picked) answer(picked);
    else if (event.key === "Escape" && no) void send(no.id, {}, "");
    else if (event.key === "Enter" && writing && no && text.trim()) answer(no);
    else if (event.key === "Enter" && !writing && !(event.target instanceof HTMLButtonElement) && usual) answer(usual);
    else return;
    event.preventDefault();
    event.stopPropagation();
  }

  return (
    <section className={listed ? "callout approval listed" : "callout approval"} aria-label={title} tabIndex={listed ? -1 : undefined} onKeyDown={onKeyDown}>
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
  const form = useId();
  const title = heading(name, ask.title);
  const ready = other.trim() !== "" || Object.values(picked).some((labels) => labels.length > 0);

  function pick(question: string, label: string, many: boolean, on: boolean) {
    setPicked((now) => {
      const before = now[question] ?? [];
      const next = many ? (on ? [...before, label] : before.filter((one) => one !== label)) : [label];
      return { ...now, [question]: next };
    });
  }
  function submit(event: FormEvent) {
    event.preventDefault();
    if (!ready || off) return;
    const answers = Object.fromEntries(Object.entries(picked).filter(([, labels]) => labels.length > 0));
    void send("", answers, other.trim());
  }

  return (
    <form className="callout approval" aria-label={title} onSubmit={submit}>
      <h4>{title}</h4>
      {ask.questions.map((question) => (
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
      <label className="other">
        Something else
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
  const first = detail.split("\n", 1)[0];
  const plan = /\bplan\b/i.test(ask.title);
  const more = plan || detail.includes("\n") || detail.length > 96;
  const shown = more && (open || (query !== "" && detail.toLowerCase().includes(query)));
  const line = (
    <>
      <b>{ask.answer}</b>
      {first && (plan || ask.kind === "question" ? <span className="about">{first}</span> : <code className="about">{first}</code>)}
    </>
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
  return ask.kind === "question" ? <Question item={item} ask={ask} /> : <Permission item={item} ask={ask} />;
}
