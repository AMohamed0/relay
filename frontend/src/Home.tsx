// The Home page: every session, sorted by who needs the person. What a
// provider asks is answered here just as in its conversation. After a break
// it leads with what happened meanwhile.
import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from "react";
import type { ReactNode } from "react";
import { Repositories } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Changed } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { AskCard } from "./ChatAsk";
import { Conversation, Viewing } from "./conversation";
import type { Item } from "./conversation";
import { Agent, Icon } from "./icons";
import { actions, news } from "./state";
import type { Session, State } from "./state";
import { GoalLine } from "./Goal";
import { StatusMark, needsYou, since, stateOf, useNow } from "./status";
import type { StateKey } from "./status";
import { useView } from "./view";
import { Mini, providerName } from "./App";
import type { Dialog } from "./App";
import "./home.css";

// How many sessions at rest, and lines of news, are listed before the rest is asked for.
const SHOWN = 6;

const working: StateKey[] = ["running", "background", "checking", "worker", "starting"];

function listed(s: State): Session[] {
  return s.sessions.filter((one) => !one.ended && !one.archived);
}

// waitingCount is the count beside Home in the sidebar: the sessions that wait for an answer.
export function waitingCount(s: State): number {
  return listed(s).filter(needsYou).length;
}

// newsCount is how many sessions have something to tell that Home has not shown yet.
export function newsCount(s: State): number {
  return s.away && !s.away.seen ? news(s).length : 0;
}

function capital(text: string): string {
  return text && text[0].toUpperCase() + text.slice(1);
}

// told is what a session that is not waiting has to say for itself, in a line.
function told(state: StateKey, session: Session, said: string): string {
  switch (state) {
    case "failed":
      return capital(session.message) || "The provider reported an error.";
    case "lost":
      return "Its program ended unexpectedly.";
    case "parked":
      return "Handed its work to another session.";
    case "approval":
      return session.asks || "Asks before it runs something.";
    case "waiting":
      return session.asks || capital(session.message) || "Has a question for you.";
    default:
      return said;
  }
}

function useChanged(session: Session, sinceMs: number): Changed | null {
  const [changed, setChanged] = useState<Changed | null>(null);
  useEffect(() => {
    let gone = false;
    Repositories.ChangedSince(session.id, sinceMs).then(
      (found) => {
        if (!gone) setChanged(found);
      },
      // A folder that cannot be read has no files to name.
      () => undefined,
    );
    return () => {
      gone = true;
    };
  }, [session.id, session.changedMs, sinceMs]);
  return changed;
}

// NewsRow is one session's line: what it finished or asks, and which files changed.
function NewsRow({ s, session, sinceMs, now }: { s: State; session: Session; sinceMs: number; now: number }) {
  const state = stateOf(session);
  const changed = useChanged(session, sinceMs);
  const recap = s.recaps[session.id];
  const said = recap && recap.saidMs > sinceMs ? recap.said : "";
  const text = told(state, session, said) || (working.includes(state) ? "Still working." : state === "exited" ? "Its program ended." : "Finished its turn.");
  const files = changed?.files ?? [];
  const first = files[0]?.split("/").pop();
  return (
    <li>
      <button type="button" className="newsrow" onClick={() => actions.pick(session)}>
        <Agent provider={session.provider} />
        <b title={session.title}>{session.title}</b>
        <span className={needsYou(session) ? "what asks" : "what"} title={text}>
          {text}
        </span>
        <small className="changed" title={files.length > 0 ? (changed?.shared ? "Changed in the shared checkout:\n" : "Changed:\n") + files.join("\n") : undefined}>
          {first && (
            <>
              <Icon name="file" />
              <span className="name">{first}</span>
              {files.length > 1 && <span className="more">+{files.length - 1}</span>}
              {changed?.shared && <span className="more">shared</span>}
            </>
          )}
        </small>
        <StatusMark state={state} word />
        <time>{since(session.changedMs, now)}</time>
      </button>
    </li>
  );
}

function News({ s, now }: { s: State; now: number }) {
  const [all, setAll] = useState(false);
  const rows = news(s);
  const some = rows.length > 0;
  const unseen = s.away !== null && !s.away.seen;
  useEffect(() => {
    if (some && unseen) actions.sawNews();
  }, [some, unseen]);
  if (!s.away || !some) return null;
  const sinceMs = s.away.sinceMs;
  const shown = all ? rows : rows.slice(0, SHOWN);
  return (
    <section className="card news" aria-labelledby="newsTitle">
      <header>
        <h2 id="newsTitle">Since you left</h2>
        <small>{since(sinceMs, now)} ago</small>
        <Mini icon="x" label="Clear" onClick={actions.clearNews} />
      </header>
      <ul>
        {shown.map((session) => (
          <NewsRow key={session.id} s={s} session={session} sinceMs={sinceMs} now={now} />
        ))}
      </ul>
      {rows.length > shown.length && (
        <button type="button" className="tiny" onClick={() => setAll(true)}>
          Show {rows.length - shown.length} more
        </button>
      )}
    </section>
  );
}

// openAsk is the first thing a provider asked that has no answer yet.
function openAsk(conversation: Conversation): Item | undefined {
  return conversation.all().find((item) => item.kind === "ask" && item.ask && !item.ask.answer);
}

// Asked shows what a session asks, with the provider's own answers, from its conversation.
function Asked({ s, session }: { s: State; session: Session }) {
  const conversation = useMemo(() => new Conversation(), [session.id]); // eslint-disable-line react-hooks/exhaustive-deps
  const [view, setView] = useState("");
  const { trouble, refusal } = useView(session, conversation, setView);
  const item = useSyncExternalStore(
    useCallback((listener: () => void) => conversation.onChange(listener), [conversation]),
    () => openAsk(conversation),
  );
  const name = providerName(s, session.provider);
  const viewing = useMemo(() => ({ view, name, refusals: refusal.count }), [view, name, refusal.count]);
  return (
    <>
      {item?.ask ? (
        <Viewing.Provider value={viewing}>
          <div className="chat">
            <div className="ask">
              <AskCard key={item.id} item={item} ask={item.ask} />
            </div>
          </div>
        </Viewing.Provider>
      ) : (
        <p>{told(stateOf(session), session, "")}</p>
      )}
      {(refusal.text || trouble) && (
        <p className="problem" role="alert">
          {capital(refusal.text || trouble)}
        </p>
      )}
    </>
  );
}

function Card({ s, session, now, children }: { s: State; session: Session; now: number; children?: ReactNode }) {
  const asks = needsYou(session);
  const parent = s.sessions.find((one) => one.id === session.parent);
  const branch = session.branch || s.repos[session.workspace]?.branch;
  const meta = [s.workspaces.find((one) => one.id === session.workspace)?.name, branch, parent && "for " + parent.title].filter(Boolean).join(" · ");
  return (
    <article className={asks ? "card homecard asks" : "card homecard"}>
      <header>
        <Agent provider={session.provider} />
        <h3>
          <button type="button" className={asks ? "title" : "title whole"} title={session.title} onClick={() => actions.pick(session)}>
            {session.title}
          </button>
        </h3>
        <StatusMark state={stateOf(session)} word />
        <time>{since(session.changedMs, now)}</time>
      </header>
      {children}
      <GoalLine s={s} session={session} />
      <footer>
        <small title={meta}>{meta}</small>
        {asks && (
          <button type="button" className="line" aria-label={"Open " + session.title} onClick={() => actions.pick(session)}>
            Open
          </button>
        )}
      </footer>
    </article>
  );
}

function Column({ name, tone, count, children }: { name: string; tone: string; count: number; children: ReactNode }) {
  if (count === 0) return null;
  return (
    <section className="homecol" aria-label={name}>
      <h2 className={tone}>
        {name} <span>{count}</span>
      </h2>
      {children}
    </section>
  );
}

export function Home({ s, open }: { s: State; open: (dialog: Dialog) => void }) {
  const now = useNow();
  const [all, setAll] = useState(false);
  const sessions = listed(s);
  // Whoever has waited longest comes first.
  const waiting = sessions.filter(needsYou).sort((a, b) => a.changedMs - b.changedMs);
  const busy = sessions.filter((one) => working.includes(stateOf(one))).sort((a, b) => b.usedMs - a.usedMs);
  const bad = (one: Session) => (["failed", "lost"].includes(stateOf(one)) ? 0 : 1);
  const resting = sessions.filter((one) => !waiting.includes(one) && !busy.includes(one)).sort((a, b) => bad(a) - bad(b) || b.changedMs - a.changedMs);
  if (sessions.length === 0) {
    const none = s.workspaces.length === 0;
    return (
      <main className="blank">
        <div className="welcome">
          <h1>No sessions yet</h1>
          <p>{none ? "Add a workspace first. The sessions you start in it show up here." : "The sessions you start show up here, the ones that need you first."}</p>
          <button type="button" className="solid" onClick={() => (none ? open({ kind: "workspace" }) : actions.newSession())}>
            {none ? "New workspace" : "New session"}
          </button>
        </div>
      </main>
    );
  }
  const need = waiting.length === 0 ? "Nothing needs you" : waiting.length + (waiting.length === 1 ? " needs you" : " need you");
  const others = [busy.length > 0 && busy.length + " working", resting.length > 0 && resting.length + " at rest"].filter(Boolean).join(", ");
  const rest = all ? resting : resting.slice(0, SHOWN);
  return (
    <main>
      <div className="page home">
        <h1>
          {need}
          {others && <span>, {others}</span>}
        </h1>
        <News s={s} now={now} />
        <div className="homecols">
          <Column name="Waiting on you" tone="amber" count={waiting.length}>
            {waiting.map((session) => (
              <Card key={session.id} s={s} session={session} now={now}>
                <Asked s={s} session={session} />
              </Card>
            ))}
          </Column>
          <Column name="Working" tone="green" count={busy.length}>
            {busy.map((session) => (
              <Card key={session.id} s={s} session={session} now={now} />
            ))}
          </Column>
          <Column name="At rest" tone="muted" count={resting.length}>
            {rest.map((session) => {
              const text = told(stateOf(session), session, s.recaps[session.id]?.said ?? "");
              return (
                <Card key={session.id} s={s} session={session} now={now}>
                  {text && <p className="said">{text}</p>}
                </Card>
              );
            })}
            {resting.length > rest.length && (
              <button type="button" className="line" onClick={() => setAll(true)}>
                Show {resting.length - rest.length} more
              </button>
            )}
          </Column>
        </div>
      </div>
    </main>
  );
}
