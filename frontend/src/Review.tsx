// A page an agent made for the person, beside the conversation it came from.
//
// What the page says is a stranger's words. Nothing it does by itself reaches the conversation: what
// it sends goes to its own server when that is still there, and otherwise is shown here, outside the
// page and word for word, for the person to send as a message. A message never answers an approval.
import { createContext, useEffect, useMemo, useRef, useState } from "react";
import { Chats, Reviews } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Mini, providerName } from "./App";
import { Icon } from "./icons";
import { sealed, told } from "./sealed";
import type { Answered } from "./sealed";
import { actions, activeSession, message, placeOf } from "./state";
import type { Review, Session, State } from "./state";
import "./review.css";

// Opener opens an address a session's conversation names. Outside a conversation there is none.
export const Opener = createContext<((address: string) => Promise<void>) | null>(null);

// words is what a page sent, as a message from the person.
async function words(title: string, url: string, type: string, body: string): Promise<string> {
  const from = `My answers on the page “${title}”:\n\n`;
  if (!body.trim()) return `I chose “${url.replace(/^.*\/(?=[^/])/, "")}” on the page “${title}”.`;
  try {
    return from + "```json\n" + JSON.stringify(JSON.parse(body), null, 2) + "\n```";
  } catch {
    // It is not JSON.
  }
  if (/^(application\/x-www-form-urlencoded|multipart\/form-data)/i.test(type)) {
    try {
      const fields = await new Response(body, { headers: { "content-type": type } }).formData();
      return from + [...fields]
        .map(([name, value]) => [name, typeof value === "string" ? value.trim() : value.name])
        .filter(([, value]) => value)
        .map(([name, value]) => `- ${name}: ${value}`)
        .join("\n");
    } catch {
      // It is not a form either.
    }
  }
  return from + body;
}

// send gives the session a message, and returns once its host has taken it.
async function send(session: string, text: string) {
  const view = await Chats.Open(session);
  try {
    await Chats.SendDraft(view, { text, attachments: [], steer: false });
  } finally {
    void Chats.Close(view);
  }
}

// The page can request a link without a gesture. Keep the destination fixed
// until the person chooses it in Relay, outside the untrusted frame.
function Destination({ address, cancel, open }: { address: string; cancel: () => void; open: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const node = dialog.current!;
    node.showModal();
    return () => node.close();
  }, []);
  return (
    <dialog className="destination" ref={dialog} onCancel={cancel} aria-labelledby="destination-title">
      <h3 id="destination-title">Open this link?</h3>
      <p dir="ltr" tabIndex={0}>{address}</p>
      <div className="buttons">
        <button className="line" type="button" onClick={cancel}>Cancel</button>
        <button className="solid" type="button" onClick={open}>Open link</button>
      </div>
    </dialog>
  );
}

function Page({ s, session, review, hidden }: { s: State; session: Session; review: Review; hidden: boolean }) {
  const [destination, setDestination] = useState("");
  useEffect(() => {
    if (hidden) setDestination("");
  }, [hidden]);
  const frame = useRef<HTMLIFrameElement>(null);
  const page = useMemo(() => sealed(review.address, review.html), [review.address, review.html]);
  const [answers, setAnswers] = useState<{ id: number; text: string } | null>(null);
  const [sending, setSending] = useState(false);
  const [note, setNote] = useState("");
  const [problem, setProblem] = useState("");
  const [lacking, setLacking] = useState(false);
  const name = providerName(s, session.provider);
  const asked = useRef(false);

  function answer(id: number, said: Answered) {
    asked.current = false;
    // The page has no origin to name. What it is told is only what its own server said.
    frame.current?.contentWindow?.postMessage({ id, ...said }, "*");
  }

  async function take(id: number, url: string, type: string, body: string) {
    if (asked.current) {
      frame.current?.contentWindow?.postMessage({ id, problem: "Relay is still waiting for the answers before these." }, "*");
      return;
    }
    asked.current = true;
    setNote("");
    setProblem("");
    try {
      const reply = await Reviews.Submit(session.id, review.address, url, type, body);
      if (reply.delivered) {
        const { status } = reply;
        const fine = status >= 200 && status < 300;
        answer(id, { status: status >= 200 && status < 600 ? status : 502, type: reply.type, body: [204, 205, 304].includes(status) ? "" : reply.body });
        if (fine) setNote("Sent to the page’s own server.");
        else setProblem(`The page’s own server answered with an error (${status}).`);
        return;
      }
      setAnswers({ id, text: await words(review.title, url, type, body) });
    } catch (error) {
      setProblem(message(error));
      answer(id, { problem: message(error) });
    }
  }

  const hear = useRef((_event: MessageEvent) => {});
  hear.current = (event) => {
    if (!event.source || event.source !== frame.current?.contentWindow) return;
    const said = told(event.data);
    if (said?.relay === "send") void take(said.id, said.url, said.type, said.body);
    else if (said?.relay === "blocked") setLacking(true);
    else if (said?.relay === "link" && !hidden && !document.hidden && !destination) {
      try {
        const url = new URL(said.url);
        if (!["http:", "https:", "file:"].includes(url.protocol) || url.username || url.password) return;
        setDestination((current) => current || url.href);
      } catch {
        // A malformed address is not a destination.
      }
    }
  };
  useEffect(() => {
    const listen = (event: MessageEvent) => hear.current(event);
    window.addEventListener("message", listen);
    return () => window.removeEventListener("message", listen);
  }, []);

  const wait = session.parked
    ? "This session is parked. Bring the work back to send them."
    : !session.live || session.legacy
      ? "This session isn’t running. Resume it to send them."
      : session.status === "blocked"
        ? `${name} is waiting for your answer in the conversation. Give that first.`
        : "";

  async function submit() {
    if (!answers) return;
    setSending(true);
    setProblem("");
    try {
      await send(session.id, answers.text);
      answer(answers.id, { status: 200, type: "application/json", body: '{"ok":true}' });
      setAnswers(null);
      setNote("Sent as a message.");
      frame.current?.focus();
    } catch (error) {
      setProblem(message(error));
    }
    setSending(false);
  }

  function drop() {
    if (!answers) return;
    answer(answers.id, { problem: "The answers were not sent." });
    setAnswers(null);
    setProblem("");
    frame.current?.focus();
  }

  const where = review.address.replace(/^http:\/\/|^.*\/(?=[^/]+$)/, "").replace(/\/$/, "");
  return (
    <section className="review" aria-label={"Page: " + review.title} hidden={hidden}>
      <div className="reviewhead">
        <Icon name="file" />
        <b title={review.title}>{review.title}</b>
        {where !== review.title && (
          <span className="muted" title={review.address}>
            {where}
          </span>
        )}
        <span className="gap" />
        <Mini icon="outside" label="Open in browser" onClick={() => void Reviews.Browser(session.id, review.address).catch((error) => setProblem(message(error)))} />
        <Mini icon="x" label="Hide page" onClick={() => actions.page(session.id, false)} />
      </div>
      {lacking && <p className="reviewnote">Parts of this page come from the network, which it can’t reach here. Open it in your browser to see them.</p>}
      {!hidden && destination && (
        <Destination address={destination} cancel={() => setDestination("")} open={() => {
          setDestination("");
          void actions.openAddress(session.id, destination).catch((error) => setProblem(message(error)));
        }} />
      )}
      <iframe ref={frame} title={review.title} sandbox="allow-scripts allow-forms" referrerPolicy="no-referrer" srcDoc={page} />
      <div className="reviewfoot" aria-live="polite">
        {answers && (
          <div className="answers" role="group" aria-label="Answers from the page">
            <b>Send these answers to {name}?</b>
            <pre tabIndex={0} aria-label="What will be sent">
              {answers.text}
            </pre>
            {wait && <p>{wait}</p>}
          </div>
        )}
        {problem && (
          <p className="problem" role="alert">
            {problem}
          </p>
        )}
        {answers && (
          <div className="buttons">
            <button type="button" className="solid" disabled={sending || wait !== ""} onClick={() => void submit()}>
              Send answers
            </button>
            <button type="button" className="line" disabled={sending} onClick={drop}>
              Don’t send
            </button>
          </div>
        )}
        {note && !answers && !problem && (
          <p className="sent">
            <Icon name="check" />
            {note}
          </p>
        )}
      </div>
    </section>
  );
}

// Pages keeps every session's page, so that one left half filled in is as it was when the person is back.
export function Pages({ s }: { s: State }) {
  const active = s.screen === "workspace" && !placeOf(s, s.workspace).split ? activeSession(s)?.id : undefined;
  return Object.entries(s.reviews).map(([id, review]) => {
    const session = s.sessions.find((one) => one.id === id);
    return session && !session.ended && <Page key={id + ":" + review.made} s={s} session={session} review={review} hidden={!review.shown || id !== active} />;
  });
}
