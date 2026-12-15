// Find in Session: looks through the conversation as it is drawn, marks every
// match and steps from one to the next.
import { useCallback, useDeferredValue, useEffect, useRef, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent, RefObject } from "react";
import { Icon } from "./icons";
import type { Conversation } from "./conversation";

// The page's rules colour these two names: every match, and the one the person is on.
const ALL = "relay-find";
const CURRENT = "relay-find-current";
// Marking text without changing the page needs a newer web view. An older one still finds, counts and scrolls.
const marks = typeof CSS !== "undefined" && "highlights" in CSS && typeof Highlight === "function";

// More matches than this are not worth stepping through, and marking them all would slow the window.
const MOST = 2000;

// Text runs on across bold, code and links, so a match may too. It never runs from one of these into the next.
const pieces = "p,li,td,th,h1,h2,h3,h4,h5,h6,pre,button,legend,label,.bubble,.notice,.fold,.head,.change>div,.status";

// matchesIn finds a text in everything drawn under root, in reading order.
function matchesIn(root: HTMLElement, query: string): Range[] {
  const out: Range[] = [];
  if (!query) return out;
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  let piece: Element | null = null;
  let nodes: Text[] = [];
  const search = () => {
    const text = nodes.map((node) => node.data).join("");
    // Lower case can change a text's length in a few alphabets. Such a piece is searched as it is written.
    const folded = text.toLowerCase();
    const [hay, needle] = folded.length === text.length ? [folded, query.toLowerCase()] : [text, query];
    let n = 0;
    let base = 0;
    for (let at = hay.indexOf(needle); at >= 0 && out.length < MOST; at = hay.indexOf(needle, at + needle.length)) {
      while (base + nodes[n].data.length <= at) base += nodes[n++].data.length;
      const range = new Range();
      range.setStart(nodes[n], at - base);
      let m = n;
      let end = base;
      while (end + nodes[m].data.length < at + needle.length) end += nodes[m++].data.length;
      range.setEnd(nodes[m], at + needle.length - end);
      out.push(range);
    }
  };
  for (let node = walker.nextNode() as Text | null; node && out.length < MOST; node = walker.nextNode() as Text | null) {
    const parent = node.parentElement;
    if (!parent) continue;
    const own = parent.closest(pieces) ?? parent;
    if (own !== piece) {
      if (nodes.length) search();
      piece = own;
      nodes = [];
    }
    nodes.push(node);
  }
  if (nodes.length) search();
  return out;
}

function unmark(root: HTMLElement | null) {
  if (marks) {
    CSS.highlights.delete(ALL);
    CSS.highlights.delete(CURRENT);
  }
  root?.querySelector(".found")?.classList.remove("found");
}

function mark(root: HTMLElement, ranges: Range[], index: number) {
  unmark(root);
  const current = ranges[index];
  if (!current) return;
  if (marks) {
    const all = new Highlight();
    for (const range of ranges) all.add(range);
    const one = new Highlight(current);
    one.priority = 1;
    CSS.highlights.set(ALL, all);
    CSS.highlights.set(CURRENT, one);
  } else {
    current.startContainer.parentElement?.closest(".item")?.classList.add("found");
  }
}

type Finding = { nonce: number; query: string };
type Matches = { index: number; count: number };

// useFind runs Find in Session for one conversation. column is what it looks through, and reveal
// brings a match into view. It returns the text being looked for, for the parts that open to show a
// match, and the bar to draw.
export function useFind(conversation: Conversation, column: RefObject<HTMLDivElement | null>, scroller: RefObject<HTMLDivElement | null>, focused: boolean, reveal: (range: Range) => void) {
  const [finding, setFinding] = useState<Finding | null>(null);
  const [matches, setMatches] = useState<Matches>({ index: -1, count: 0 });
  const ranges = useRef<Range[]>([]);
  const at = useRef(-1);
  const open = finding !== null && focused;
  const query = open ? finding.query : "";
  // The parts that open for a match are told a moment after the typing, so each key stays quick.
  const sought = useDeferredValue(query.toLowerCase());

  // look searches again. A new text goes to the first match at or below the top of what is on screen,
  // and the same text keeps the match the person is on.
  const look = useCallback(
    (fresh: boolean) => {
      const root = column.current;
      const box = scroller.current;
      if (!root || !box) return;
      const found = matchesIn(root, query);
      let index = Math.min(at.current, found.length - 1);
      if (fresh || index < 0) {
        const top = box.getBoundingClientRect().top;
        const below = (range: Range) => (range.startContainer.parentElement?.closest(".col > *")?.getBoundingClientRect().bottom ?? 0) > top;
        let low = 0;
        let high = found.length;
        while (low < high) {
          const mid = (low + high) >> 1;
          if (below(found[mid])) high = mid;
          else low = mid + 1;
        }
        index = found.length === 0 ? -1 : Math.min(low, found.length - 1);
      }
      ranges.current = found;
      at.current = index;
      mark(root, found, index);
      setMatches({ index, count: found.length });
      if (fresh && found[index]) reveal(found[index]);
    },
    [column, scroller, query, reveal],
  );

  // Search when the text changes, once the parts holding a match have opened.
  useEffect(() => {
    if (sought !== query.toLowerCase()) return;
    if (!query) {
      ranges.current = [];
      at.current = -1;
      unmark(column.current);
      setMatches({ index: -1, count: 0 });
      return;
    }
    look(true);
  }, [sought, query, look, column]);

  // The conversation changes under an open search. It is searched again a moment later, not on every change.
  useEffect(() => {
    if (!query) return;
    let timer = 0;
    const off = conversation.onChange(() => {
      if (!timer) {
        timer = window.setTimeout(() => {
          timer = 0;
          look(false);
        }, 250);
      }
    });
    return () => {
      off();
      clearTimeout(timer);
    };
  }, [conversation, query, look]);

  // The marks belong to this conversation and go when it leaves the screen.
  useEffect(() => {
    const root = column.current;
    return () => unmark(root);
  }, [column]);

  // Find in Session opens in the pane that has the focus. Asking again while it is open brings it back to the field.
  useEffect(() => {
    if (!focused) return;
    const onFind = () => setFinding((now) => ({ nonce: (now?.nonce ?? 0) + 1, query: now?.query ?? "" }));
    window.addEventListener("relay:find", onFind);
    return () => window.removeEventListener("relay:find", onFind);
  }, [focused]);

  function step(forward: boolean) {
    const found = ranges.current;
    const root = column.current;
    if (!root || found.length === 0) return;
    const index = (at.current + (forward ? 1 : -1) + found.length) % found.length;
    at.current = index;
    mark(root, found, index);
    setMatches({ index, count: found.length });
    reveal(found[index]);
  }

  function close() {
    setFinding(null);
    // The person goes back to where they type.
    column.current?.closest(".pane")?.querySelector<HTMLTextAreaElement>(".composer textarea")?.focus();
  }

  const bar = open ? <Finder nonce={finding.nonce} query={finding.query} matches={matches} onQuery={(text) => setFinding({ nonce: finding.nonce, query: text })} onStep={step} onClose={close} /> : null;
  return { sought, bar };
}

// Finder is the find bar over a conversation. Enter and the down arrow go to the next match,
// Shift+Enter and the up arrow to the previous one, and Escape closes it.
function Finder({ nonce, query, matches, onQuery, onStep, onClose }: { nonce: number; query: string; matches: Matches; onQuery: (query: string) => void; onStep: (forward: boolean) => void; onClose: () => void }) {
  const field = useRef<HTMLInputElement>(null);
  useEffect(() => {
    field.current?.focus();
    field.current?.select();
  }, [nonce]);
  const tally = !query ? "" : matches.count === 0 ? "No matches" : `${matches.index + 1} of ${matches.count >= MOST ? "many" : matches.count}`;
  function onKeyDown(event: ReactKeyboardEvent<HTMLInputElement>) {
    if (event.key === "Escape") {
      event.preventDefault();
      onClose();
    } else if (event.key === "Enter") {
      event.preventDefault();
      onStep(!event.shiftKey);
    } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      onStep(event.key === "ArrowDown");
    }
  }
  return (
    <form className="find" role="search" aria-label="Find in session" onSubmit={(event) => event.preventDefault()}>
      <input ref={field} type="text" name="find" aria-label="Find in session" placeholder="Find in session" autoComplete="off" spellCheck={false} value={query} onChange={(event) => onQuery(event.target.value)} onKeyDown={onKeyDown} />
      <span className="count" aria-live="polite">
        {tally}
      </span>
      <button type="button" className="mini" aria-label="Previous match" title="Previous match (Shift+Enter)" disabled={matches.count === 0} onClick={() => onStep(false)}>
        <Icon name="above" />
      </button>
      <button type="button" className="mini" aria-label="Next match" title="Next match (Enter)" disabled={matches.count === 0} onClick={() => onStep(true)}>
        <Icon name="down" />
      </button>
      <button type="button" className="mini" aria-label="Close find" title="Close (Escape)" onClick={onClose}>
        <Icon name="x" />
      </button>
    </form>
  );
}
