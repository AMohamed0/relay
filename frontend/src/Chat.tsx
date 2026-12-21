// A session's conversation, drawn by Relay: what the person wrote, what the
// provider said and did, and what it asks. The provider's own screen is never shown.
import { useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { MutableRefObject, ReactNode } from "react";
import { Events } from "@wailsio/runtime";
import { RelayChatEnded, RelayChatUpdated } from "../bindings/events";
import { Chats } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { ChatEvent } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Icon } from "./icons";
import { message } from "./state";
import type { Session } from "./state";
import { Conversation, Finding, Viewing, useAround, useDoing, useKnown, useList, useNews } from "./conversation";
import { Entry, span } from "./ChatItems";
import { useFind } from "./ChatFind";
import { useStick } from "./ChatScroll";
import "./chat.css";

// A long conversation is drawn from its end: the newest items at once, so the session opens where
// the person left it, and the older ones a few at a time after that, so the window never waits on
// them. How many at a time follows how long the last few took, to stay within a frame on any Mac.
const FIRST = 40;
const FRAME = 8;

function Items({ conversation }: { conversation: Conversation }) {
  const ids = useList(conversation);
  const known = useKnown(conversation);
  // skip is how many of the oldest items are not drawn yet. It is counted once the conversation is here.
  const [skip, setSkip] = useState(-1);
  const pace = useRef({ step: 12, asked: 0 });
  // The newest items are always drawn, also when the conversation is replaced by a shorter one.
  const from = Math.min(skip < 0 ? ids.length : skip, Math.max(0, ids.length - FIRST));
  useLayoutEffect(() => {
    const { step, asked } = pace.current;
    if (asked) pace.current.step = Math.round(Math.min(48, Math.max(6, (step * FRAME) / Math.max(performance.now() - asked, 1))));
  }, [skip]);
  useEffect(() => {
    if (!known || skip === 0) return;
    if (skip < 0) return setSkip(Math.max(0, ids.length - FIRST));
    const timer = window.setTimeout(() => {
      pace.current.asked = performance.now();
      setSkip((now) => Math.max(0, now - pace.current.step));
    }, 0);
    return () => clearTimeout(timer);
    // The count is read once, when the conversation arrives.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [known, skip]);
  return (from === 0 ? ids : ids.slice(from)).map((id) => <Entry key={id} conversation={conversation} id={id} />);
}

// Elapsed counts the seconds since a turn began.
function Elapsed({ since }: { since: number }) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  return <time>{span(Math.max(now - since, 1000))}</time>;
}

// Status is the line under the last item: what the provider is doing now, and the way to stop it.
function Status({ conversation, name, view }: { conversation: Conversation; name: string; view: string }) {
  const around = useAround(conversation);
  const doing = useDoing(conversation);
  const known = useKnown(conversation);
  const { refusals } = useContext(Viewing);
  const [stopping, setStopping] = useState(false);
  const [problem, setProblem] = useState("");
  // The button comes back when the provider's state moves on, or when its side turns the stop down.
  useEffect(() => {
    setStopping(false);
    setProblem("");
  }, [doing, refusals]);
  async function stop() {
    setStopping(true);
    setProblem("");
    try {
      await Chats.Stop(view);
    } catch (error) {
      setProblem(message(error));
      setStopping(false);
    }
  }
  if (!known) return null;
  if (doing.message && (doing.status === "error" || doing.kind === "auth")) {
    return (
      <div className="status">
        <section className="callout block" role="alert">
          <h4>{doing.kind === "auth" ? `${name} is signed out` : `${name} reported a problem`}</h4>
          <p>{doing.message}</p>
        </section>
      </div>
    );
  }
  if (doing.status === "working") {
    return (
      <div className="status">
        <span className="mark running">
          <i className="state running" aria-hidden="true" />
        </span>
        <span>Working</span>
        {doing.sinceMs > 0 && <Elapsed key={doing.sinceMs} since={doing.sinceMs} />}
        {around?.working && <span className="hint">{around.working}</span>}
        <button type="button" className="line stop" disabled={stopping || !view} onClick={() => void stop()}>
          {stopping ? "Stopping" : "Stop"}
        </button>
        {problem && (
          <span className="problem" role="alert">
            {problem}
          </span>
        )}
      </div>
    );
  }
  if (doing.status === "blocked") {
    return (
      <div className="status">
        <span className="mark waiting">
          <i className="state waiting" aria-hidden="true" />
        </span>
        <span>Waiting for your answer</span>
      </div>
    );
  }
  if (doing.status === "") {
    return (
      <div className="status">
        <span className="mark">
          <i className="state idle" aria-hidden="true" />
        </span>
        <span>Starting {name}</span>
      </div>
    );
  }
  return null;
}

// Empty is what an open conversation shows before anything was said in it.
function Empty({ conversation, name }: { conversation: Conversation; name: string }) {
  const none = useList(conversation).length === 0;
  const known = useKnown(conversation);
  const doing = useDoing(conversation);
  if (!known || !none || doing.status === "working" || doing.status === "") return null;
  return (
    <div className="empty">
      <h3>No messages yet</h3>
      <p>Write to {name} below. Its replies, the steps it takes and anything it asks you appear here.</p>
    </div>
  );
}

// Spoken reads out what a person who cannot see the window should hear: a finished reply, a new
// ask, a notice. The conversation itself stays silent while it is written, a few characters at a time.
function Spoken({ conversation, name }: { conversation: Conversation; name: string }) {
  const news = useNews(conversation);
  let text = "";
  if (news?.ask) text = `${name} ${news.ask.title.toLowerCase()}: ${news.ask.detail.split("\n", 1)[0]}`;
  else if (news) text = news.text.slice(0, 600);
  return (
    <p className="sr" role="status">
      {text}
    </p>
  );
}

// Chat follows a session's conversation for as long as it is on screen. Leaving closes the view
// only: the provider keeps running. gone is drawn after the conversation when the session's
// program has ended, so what it last said can still be read.
export function Chat({ conversation, session, name, focused, view, sent, onView, settleRef, gone }: { conversation: Conversation; session: Session; name: string; focused: boolean; view: string; sent: number; onView: (view: string) => void; settleRef?: MutableRefObject<() => void>; gone: ReactNode }) {
  // round counts the views that closed under the person, so a new one opens when the program is back.
  const [round, setRound] = useState(0);
  // trouble is why the conversation could not be opened, and refusal what the provider's side turned down.
  const [trouble, setTrouble] = useState("");
  const [refusal, setRefusal] = useState({ text: "", count: 0 });
  const scroller = useRef<HTMLDivElement>(null);
  const column = useRef<HTMLDivElement>(null);
  const { away, latest, reveal, settle } = useStick(scroller, column);
  const { sought, bar } = useFind(conversation, column, scroller, focused, reveal);

  useLayoutEffect(() => {
    if (!settleRef) return;
    settleRef.current = settle;
    return () => {
      if (settleRef.current === settle) settleRef.current = () => {};
    };
  }, [settleRef, settle]);

  useEffect(() => {
    if (!session.live || session.legacy) return;
    let open = "";
    let closed = false;
    let retry = 0;
    // Changes or an immediate close can arrive before Open returns the view's ID.
    let early: ChatEvent[] = [];
    const earlyEnded = new Set<string>();
    const take = (event: ChatEvent) => {
      if (event.updates?.length) conversation.apply(event.updates);
      if (event.problem) setRefusal((now) => ({ text: event.problem, count: now.count + 1 }));
    };
    const again = () => {
      if (!closed) retry = window.setTimeout(() => setRound((n) => n + 1), 1000);
    };
    const offUpdate = Events.On(RelayChatUpdated, (event) => {
      if (!open) early.push(event.data);
      else if (event.data.view === open) take(event.data);
    });
    // The provider's program has gone. If the session is still live, it is being started again: look in a moment.
    const offEnd = Events.On(RelayChatEnded, (event) => {
      if (!open) {
        if (typeof event.data === "string") earlyEnded.add(event.data);
        return;
      }
      if (event.data !== open) return;
      open = "";
      onView("");
      again();
    });
    Chats.Open(session.id).then(
      (id) => {
        if (closed) return void Chats.Close(id);
        for (const event of early) if (event.view === id) take(event);
        early = [];
        if (earlyEnded.has(id)) {
          earlyEnded.clear();
          onView("");
          again();
          return;
        }
        earlyEnded.clear();
        open = id;
        setTrouble("");
        onView(id);
      },
      // The core refused, most likely because the program just ended. Ask again in a moment, not in a tight loop.
      (error) => {
        if (closed) return;
        setTrouble(message(error));
        again();
      },
    );
    return () => {
      closed = true;
      clearTimeout(retry);
      offUpdate();
      offEnd();
      if (open) void Chats.Close(open);
      onView("");
    };
  }, [conversation, session.id, session.live, session.legacy, session.terminal, round, onView]);

  // A message the person just sent is theirs to see, wherever they had scrolled to.
  // What was turned down before it no longer applies.
  useEffect(() => {
    if (sent === 0) return;
    latest();
    setRefusal((now) => ({ text: "", count: now.count }));
  }, [sent, latest]);

  const viewing = useMemo(() => ({ view, name, refusals: refusal.count }), [view, name, refusal.count]);

  return (
    <div className="chatbox">
      <div className="chat" ref={scroller} role="log" aria-live="off" aria-label={`Conversation with ${name}`} tabIndex={0}>
        <Viewing.Provider value={viewing}>
          <Finding.Provider value={sought}>
            <div className="col" ref={column}>
              <Items conversation={conversation} />
              {session.live && !session.legacy && <Empty conversation={conversation} name={name} />}
              {session.live && !session.legacy && <Opening conversation={conversation} trouble={trouble} />}
              {session.live && !session.legacy && <Status conversation={conversation} name={name} view={view} />}
              {session.live && refusal.text && (
                <p className="problem" role="alert">
                  {refusal.text}
                </p>
              )}
              {gone && <div className="gone">{gone}</div>}
            </div>
          </Finding.Provider>
        </Viewing.Provider>
      </div>
      <Spoken conversation={conversation} name={name} />
      {away && (
        <div className="latest">
          <button type="button" className="line" onClick={latest}>
            <Icon name="down" />
            Jump to latest
          </button>
        </div>
      )}
      {bar}
    </div>
  );
}

// Opening is what shows until the conversation arrives, and why when it cannot.
function Opening({ conversation, trouble }: { conversation: Conversation; trouble: string }) {
  const known = useKnown(conversation);
  if (known && !trouble) return null;
  if (trouble) {
    return (
      <p className="opening problem" role="alert">
        {trouble[0].toUpperCase() + trouble.slice(1)}. Relay is trying again.
      </p>
    );
  }
  return (
    <p className="opening" role="status">
      Opening the conversation
    </p>
  );
}
