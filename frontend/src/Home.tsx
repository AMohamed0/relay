// The Home page: every session on a line, sorted by who needs the person,
// with what can be done next. What a provider asks is answered here just as
// in its conversation. After a break, what happened meanwhile is marked new.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import type { MouseEvent, ReactNode, RefObject } from "react";
import { Repositories } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Changed } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { AskCard, useAnswer } from "./ChatAsk";
import { Conversation, Viewing } from "./conversation";
import type { Ask, Item, Option } from "./conversation";
import { Agent, Icon } from "./icons";
import { actions, message, news } from "./state";
import type { Session, State } from "./state";
import { GoalLine } from "./Goal";
import { needsYou, since, stateOf, useNow } from "./status";
import type { StateKey } from "./status";
import { useView } from "./view";
import { Mini, providerName } from "./App";
import type { Dialog } from "./App";
import "./home.css";

// How many sessions at rest are listed before the rest is asked for.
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

// openAsk is the first thing a provider asked that has no answer yet.
function openAsk(conversation: Conversation): Item | undefined {
  return conversation.openAsk();
}

// useRun does what a row's button asks for, and keeps what went wrong.
function useRun() {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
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
  return { busy, problem, run };
}

// once leaves out the second click of a double click, which would land on whatever took the row's place.
function once(act: () => void) {
  return (event: MouseEvent) => {
    if (event.detail < 2) act();
  };
}

// sentence is the first sentence of what a session said.
const sentenceSegmenter = new Intl.Segmenter("en", { granularity: "sentence" });
function sentence(text: string): string {
  for (const { segment } of sentenceSegmenter.segment(text)) return segment.trim();
  return "";
}

// FreshMark says a session did something while the person was away, and how many files it changed.
function FreshMark({ session, sinceMs }: { session: Session; sinceMs: number }) {
  const changed = useChanged(session, sinceMs);
  const files = changed?.files ?? [];
  return (
    <span className="fresh" title={files.length > 0 ? (changed?.shared ? "Changed in the shared checkout:\n" : "Changed:\n") + files.join("\n") : undefined}>
      New{files.length > 0 && " · " + files.length + (files.length === 1 ? " file" : " files")}
    </span>
  );
}

// Fold is how the rows of one session are told: which of its helpers are folded under it, and what is new.
type Fold = { s: State; now: number; helpers: Map<string, Session[]>; fresh: Set<string> };

// Row is a session on one line: what it is, what goes on in it, and what can be done next.
function Row({ fold, session, line, asks = false, buttons, children }: { fold: Fold; session: Session; line: ReactNode; asks?: boolean; buttons: ReactNode; children?: ReactNode }) {
  const { s, now, fresh } = fold;
  const [open, setOpen] = useState(false);
  const helpers = fold.helpers.get(session.id) ?? [];
  const bad = helpers.filter(ended).length;
  const branch = session.copied ? "Private copy" : session.branch || s.repos[session.workspace]?.branch;
  const where = [session.title, [s.workspaces.find((one) => one.id === session.workspace)?.name, branch].filter(Boolean).join(" · ")].filter(Boolean).join("\n");
  return (
    <li className={asks ? "homerow asks" : "homerow"}>
      <div className="rowtop">
        <Agent provider={session.provider} />
        <div className="rowtext">
          <h3>
            <button type="button" className={asks ? "title" : "title whole"} title={where} onClick={() => actions.pick(session)}>
              {session.title}
            </button>
            {s.away && fresh.has(session.id) ? <FreshMark session={session} sinceMs={s.away.sinceMs} /> : helpers.some((one) => fresh.has(one.id)) && <span className="fresh">New</span>}
          </h3>
          {line}
          <GoalLine s={s} session={session} />
        </div>
        <div className="rowside">
          {helpers.length > 0 && (
            <button type="button" className={open ? "tiny open" : "tiny"} aria-expanded={open} onClick={() => setOpen(!open)}>
              {helpers.length + (helpers.length === 1 ? " helper" : " helpers")}
              {bad > 0 && <span className="red">, {bad} stopped</span>}
              <Icon name="right" />
            </button>
          )}
          <time>{since(session.changedMs, now)}</time>
        </div>
        <div className="rowacts">{buttons}</div>
      </div>
      {children}
      {open && helpers.length > 0 && (
        <ul className="helpers" aria-label={"Helpers of " + session.title}>
          {helpers.map((one) => (
            <RestingRow key={one.id} fold={fold} session={one} />
          ))}
        </ul>
      )}
    </li>
  );
}

function Problem({ text }: { text: string }) {
  if (!text) return null;
  return (
    <p className="problem" role="alert">
      {capital(text)}
    </p>
  );
}

function Open({ session }: { session: Session }) {
  return (
    <button type="button" className="line" aria-label={"Open " + session.title} onClick={() => actions.pick(session)}>
      Open
    </button>
  );
}

function ended(session: Session): boolean {
  return ["failed", "lost"].includes(stateOf(session));
}

function RestingRow({ fold, session }: { fold: Fold; session: Session }) {
  const { busy, problem, run } = useRun();
  const state = stateOf(session);
  const said = fold.s.recaps[session.id]?.said ?? "";
  const text = told(state, session, said) || (state === "exited" ? "Its program ended." : state === "idle" ? "Ready for a message." : "Finished its turn.");
  return (
    <Row
      fold={fold}
      session={session}
      line={
        <p className={ended(session) ? "said red" : "said"} title={text}>
          {sentence(text)}
        </p>
      }
      buttons={
        <>
          {!session.live && session.resumable && (
            <button type="button" className="line" aria-label={"Resume " + session.title} disabled={busy} onClick={once(() => void run(() => actions.resume(session.id)))}>
              Resume
            </button>
          )}
          {!session.live && (
            <button type="button" className="line" aria-label={"Archive " + session.title} disabled={busy} onClick={once(() => void run(() => actions.archive(session.id, true)))}>
              Archive
            </button>
          )}
          {(session.live || !session.resumable) && <Open session={session} />}
        </>
      }
    >
      <Problem text={problem} />
    </Row>
  );
}

// quickAnswers are the plain yes and no to a command that can be given from its line. Anything
// that asks for more than one command to run once is read in full first.
function quickAnswers(ask: Ask | undefined): { yes: Option; no: Option } | undefined {
  if (!ask || ask.kind !== "permission" || ask.title !== "Asks before running" || ask.diff || !ask.detail.trim() || ask.detail.trim().includes("\n")) return undefined;
  if (ask.heading && ask.heading !== "Bash command") return undefined;
  const yes = ask.options.filter((option) => option.style === "allow");
  const no = ask.options.find((option) => option.style === "deny");
  return yes.length === 1 && no ? { yes: yes[0], no } : undefined;
}

// useFits says whether all the text in a box can be seen, so that nobody allows what is cut off.
function useFits(box: RefObject<HTMLElement | null>, text: string): boolean {
  const [fits, setFits] = useState(false);
  useLayoutEffect(() => {
    const root = box.current;
    if (!root) return;
    const look = () => setFits([...root.querySelectorAll<HTMLElement>("[data-whole]")].every((one) => one.clientWidth > 0 && one.scrollWidth <= one.clientWidth && one.scrollHeight <= one.clientHeight + 1));
    look();
    const watch = new ResizeObserver(look);
    watch.observe(root);
    return () => watch.disconnect();
  }, [box, text]);
  return fits;
}

function Quick({ item, yes, no, tell }: { item: Item; yes: Option; no: Option; tell: (problem: string) => void }) {
  const { send, problem, off } = useAnswer(item);
  useEffect(() => {
    tell(problem);
    // What went wrong with this answer says nothing about the next ask.
    return () => tell("");
  }, [problem, tell]);
  return (
    <>
      <button type="button" className="line" data-option={no.id} title={no.label} disabled={off} onClick={once(() => void send(no.id, {}, ""))}>
        Deny
      </button>
      <button type="button" className="solid" data-option={yes.id} title={yes.label} disabled={off} onClick={once(() => void send(yes.id, {}, ""))}>
        Allow
      </button>
    </>
  );
}

// WaitingRow shows what a session asks, with the provider's own answers, from its conversation.
function WaitingRow({ fold, session }: { fold: Fold; session: Session }) {
  const conversation = useMemo(() => new Conversation(), [session.id]); // eslint-disable-line react-hooks/exhaustive-deps
  const [view, setView] = useState("");
  const { trouble, refusal } = useView(session, conversation, setView);
  const item = useSyncExternalStore(
    useCallback((listener: () => void) => conversation.onChange(listener), [conversation]),
    () => openAsk(conversation),
  );
  // unfolded is the ask that is read in full. The next one starts folded again.
  const [unfolded, setUnfolded] = useState("");
  const [failed, setFailed] = useState("");
  const name = providerName(fold.s, session.provider);
  const viewing = useMemo(() => ({ view, name, refusals: refusal.count }), [view, name, refusal.count]);
  const ask = item?.ask ?? undefined;
  const question = ask?.kind === "question";
  const detail = ask?.detail.trim() ?? "";
  // A command or plan of several lines is told by its first, and read in full in the unfolded row.
  const [first, ...more] = detail.split("\n");
  const about = question ? ask?.questions[0]?.text || detail : ask?.note?.trim() || ask?.title;
  const box = useRef<HTMLDivElement>(null);
  const fits = useFits(box, item?.id + "\n" + about + "\n" + detail);
  const open = item !== undefined && unfolded === item.id;
  const quick = fits && !open ? quickAnswers(ask) : undefined;
  const toggle = item && (quick ? (
    <Mini icon="down" label={"All answers for " + session.title} onClick={() => setUnfolded(item.id)} />
  ) : (
    <button type="button" className={open ? "line" : "solid"} aria-expanded={open} aria-label={(open ? "Fold " : question ? "Answer " : "Review ") + session.title} onClick={() => setUnfolded(open ? "" : item.id)}>
      {open ? "Fold" : question ? "Answer" : "Review"}
    </button>
  ));
  return (
    <Viewing.Provider value={viewing}>
      <Row
        fold={fold}
        session={session}
        asks
        line={
          <div ref={box} className="asked" hidden={open}>
            <p data-whole title={about}>
              {about || told(stateOf(session), session, "")}
            </p>
            {ask && !question && detail && <code data-whole>{first + (more.length > 0 ? " …" : "")}</code>}
          </div>
        }
        buttons={
          <>
            {toggle ?? <Open session={session} />}
            {quick && item && <Quick key={item.id} item={item} yes={quick.yes} no={quick.no} tell={setFailed} />}
          </>
        }
      >
        {open && ask && (
          <div className="chat">
            <div className="ask">
              <AskCard key={item.id} item={item} ask={ask} />
            </div>
          </div>
        )}
        <Problem text={failed || refusal.text || trouble} />
      </Row>
    </Viewing.Provider>
  );
}

function Group({ name, tone, count, children }: { name: string; tone: string; count: number; children: ReactNode }) {
  if (count === 0) return null;
  return (
    <section className="homegroup" aria-label={name}>
      <h2 className={tone}>
        {name} <span>{count}</span>
      </h2>
      {children}
    </section>
  );
}

// foldHelpers puts each session at rest that another one started under the session the work began
// with, as long as that one is listed. A helper that works or waits keeps a row of its own.
function foldHelpers(sessions: Session[], atRest: (one: Session) => boolean): Map<string, Session[]> {
  const byID = new Map(sessions.map((one) => [one.id, one]));
  const helpers = new Map<string, Session[]>();
  for (const one of sessions) {
    if (!atRest(one)) continue;
    let top = one;
    const seen = new Set([one.id]);
    for (let next = byID.get(top.parent); next && !seen.has(next.id); next = byID.get(top.parent)) {
      seen.add(next.id);
      top = next;
    }
    if (top !== one) helpers.set(top.id, [...(helpers.get(top.id) ?? []), one]);
  }
  return helpers;
}

export function Home({ s, open }: { s: State; open: (dialog: Dialog) => void }) {
  const now = useNow();
  const [all, setAll] = useState(false);
  const sessions = listed(s);
  // Whoever has waited longest comes first.
  const waiting = sessions.filter(needsYou).sort((a, b) => a.changedMs - b.changedMs);
  const waitingIds = new Set(waiting.map((one) => one.id));
  const busy = sessions.filter((one) => !waitingIds.has(one.id) && working.includes(stateOf(one))).sort((a, b) => b.usedMs - a.usedMs);
  const busyIds = new Set(busy.map((one) => one.id));
  const order = (a: Session, b: Session) => Number(ended(b)) - Number(ended(a)) || b.changedMs - a.changedMs;
  const atRest = sessions.filter((one) => !waitingIds.has(one.id) && !busyIds.has(one.id)).sort(order);
  const atRestIds = new Set(atRest.map((one) => one.id));
  const helpers = foldHelpers(sessions, (one) => atRestIds.has(one.id));
  for (const list of helpers.values()) list.sort(order);
  const folded = new Set([...helpers.values()].flat());
  const resting = atRest.filter((one) => !folded.has(one));
  const fresh = new Set(news(s).map((one) => one.id));
  const some = fresh.size > 0;
  const unseen = s.away !== null && !s.away.seen;
  useEffect(() => {
    if (some && unseen) actions.sawNews();
  }, [some, unseen]);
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
  const isFresh = (one: Session) => fresh.has(one.id) || (helpers.get(one.id) ?? []).some((helper) => fresh.has(helper.id));
  const rest = resting.filter((one, i) => all || i < SHOWN || isFresh(one));
  const fold: Fold = { s, now, helpers, fresh };
  return (
    <main>
      <div className="page home">
        <h1>{need}</h1>
        {(others || some) && (
          <p className="sum">
            {others && <span>{others}</span>}
            {some && s.away && (
              <span className="away">
                {fresh.size} new since you left {since(s.away.sinceMs, now)} ago
                <Mini icon="x" label="Clear what is new" onClick={actions.clearNews} />
              </span>
            )}
          </p>
        )}
        <Group name="Waiting on you" tone="amber" count={waiting.length}>
          <ul className="homerows asks">
            {waiting.map((session) => (
              <WaitingRow key={session.id} fold={fold} session={session} />
            ))}
          </ul>
        </Group>
        <Group name="Working" tone="green" count={busy.length}>
          <ul className="homerows">
            {busy.map((session) => {
              const place = s.workspaces.find((one) => one.id === session.workspace)?.name;
              return <Row key={session.id} fold={fold} session={session} line={stateOf(session) !== "checking" && <p className="said">{(stateOf(session) === "starting" ? "Starting" : "Working") + (place ? " in " + place : "")}</p>} buttons={<Open session={session} />} />;
            })}
          </ul>
        </Group>
        <Group name="At rest" tone="muted" count={resting.length}>
          <ul className="homerows">
            {rest.map((session) => (
              <RestingRow key={session.id} fold={fold} session={session} />
            ))}
          </ul>
          {resting.length > rest.length && (
            <button type="button" className="line" onClick={() => setAll(true)}>
              Show {resting.length - rest.length} more
            </button>
          )}
        </Group>
      </div>
    </main>
  );
}
