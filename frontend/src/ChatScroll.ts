// Keeps a conversation where the person expects it while it changes under them.
// At the end, it stays at the end as more is written. Anywhere else it stays on
// what they are reading, whatever is added, opened or first laid out around it.
// Web views differ in whether they keep a reader's place themselves, so it is
// done here for all of them.
import { useCallback, useEffect, useRef, useState } from "react";
import type { RefObject } from "react";

// How near the end counts as being at it, and how far from it the way back is offered, in pixels.
const NEAR = 32;
const FAR = 120;
// How long after the last movement the scrolling counts as over, in milliseconds.
const CALM = 150;

export function useStick(scroller: RefObject<HTMLDivElement | null>, column: RefObject<HTMLDivElement | null>) {
  const pinned = useRef(true);
  // held is the item the person's place is kept by, and where on screen it belongs.
  const held = useRef<{ item: Element; top: number } | null>(null);
  // last is where the conversation was scrolled to when it was last looked at, and up whether it was moving up.
  const last = useRef(0);
  const up = useRef(false);
  const calm = useRef(0);
  const [away, setAway] = useState(false);

  // choose picks the item to hold: one that starts on screen, since an item cut by the top edge may
  // still be about to take its real height. At rest it is the first such item, so what opens below
  // it grows downwards. While the person scrolls up it is the lowest one, which they have already
  // seen, so the items coming in above it can settle without moving it. An item taller than the
  // screen is held by its own top.
  const choose = useCallback(
    (up: boolean) => {
      const box = scroller.current;
      const items = column.current?.children;
      if (!box || !items || pinned.current) return void (held.current = null);
      const { top: edge, bottom: end } = box.getBoundingClientRect();
      let low = 0;
      let high = items.length - 1;
      while (low < high) {
        const mid = (low + high) >> 1;
        if (items[mid].getBoundingClientRect().bottom > edge) high = mid;
        else low = mid + 1;
      }
      let item = items[low];
      for (let i = low; i < items.length; i++) {
        const top = items[i].getBoundingClientRect().top;
        if (top >= end) break;
        if (top < edge) continue;
        item = items[i];
        if (!up) break;
      }
      held.current = item ? { item, top: item.getBoundingClientRect().top - edge } : null;
    },
    [scroller, column],
  );

  // notice takes in how far the conversation has scrolled since it was last looked at. A web view may
  // report a scroll after it reports the change of size that the scroll caused, so both ask here.
  const notice = useCallback(() => {
    const box = scroller.current;
    if (!box) return;
    const moved = box.scrollTop - last.current;
    if (moved === 0) return;
    const left = box.scrollHeight - box.scrollTop - box.clientHeight;
    // Moving up means reading back. Moving down to the end, or being put there, means following again.
    if (moved < 0 && left > 8) pinned.current = false;
    else if (left <= 1 || (left < NEAR && moved > 0)) pinned.current = true;
    last.current = box.scrollTop;
    up.current = moved < 0;
    // The held item moved by as much as the person scrolled. Anything more is the layout's doing, and settle undoes it.
    if (held.current) held.current.top -= moved;
  }, [scroller]);

  // settle runs after every change of size and every scroll, before the window paints: it goes
  // back to the end, or puts the held item back where it belongs.
  const settle = useCallback(() => {
    const box = scroller.current;
    if (!box) return;
    notice();
    const now = held.current;
    if (pinned.current) {
      held.current = null;
      box.scrollTop = box.scrollHeight;
    } else if (now?.item.isConnected) {
      const edge = box.getBoundingClientRect().top;
      const moved = now.item.getBoundingClientRect().top - edge - now.top;
      if (Math.abs(moved) >= 1) {
        box.scrollTop += moved;
        // At either end the conversation cannot move that far. Where the item is now is where it stays.
        now.top = now.item.getBoundingClientRect().top - edge;
      }
    } else {
      choose(false);
    }
    // What was moved here is not the person's doing.
    last.current = box.scrollTop;
    setAway(!pinned.current && box.scrollHeight - box.scrollTop - box.clientHeight > FAR);
  }, [scroller, notice, choose]);

  useEffect(() => {
    const box = scroller.current;
    const inner = column.current;
    if (!box || !inner) return;
    const onScroll = () => {
      settle();
      if (pinned.current) return;
      // An item that has left the screen cannot keep the place. Another one takes over.
      const { top: edge, bottom: end } = box.getBoundingClientRect();
      const place = held.current?.item.getBoundingClientRect();
      if (!place || place.bottom <= edge || place.top >= end) choose(up.current);
      clearTimeout(calm.current);
      calm.current = window.setTimeout(() => choose(false), CALM);
    };
    // The wheel says so at once: a slow scroll up must not be pulled back by text that is still arriving.
    const onWheel = (event: WheelEvent) => {
      if (event.deltaY < 0 && box.scrollTop > 0) pinned.current = false;
    };
    const observer = new ResizeObserver(settle);
    observer.observe(box);
    observer.observe(inner);
    box.addEventListener("scroll", onScroll, { passive: true });
    box.addEventListener("wheel", onWheel, { passive: true });
    return () => {
      clearTimeout(calm.current);
      observer.disconnect();
      box.removeEventListener("scroll", onScroll);
      box.removeEventListener("wheel", onWheel);
    };
  }, [scroller, column, settle, choose]);

  // latest goes to the end of the conversation and follows it again.
  const latest = useCallback(() => {
    const box = scroller.current;
    if (!box) return;
    pinned.current = true;
    held.current = null;
    box.scrollTop = box.scrollHeight;
    last.current = box.scrollTop;
    setAway(false);
  }, [scroller]);

  // reveal brings a place in the text into view and stays there. Items between here and there take
  // their real height as they are first drawn, so the place is checked again over the next frames.
  const reveal = useCallback(
    (range: Range, tries = 4) => {
      const box = scroller.current;
      if (!box || !range.startContainer.isConnected) return;
      pinned.current = false;
      const view = box.getBoundingClientRect();
      let at = range.getBoundingClientRect();
      if (at.height === 0) {
        range.startContainer.parentElement?.scrollIntoView({ block: "center" });
        at = range.getBoundingClientRect();
      }
      // The find bar covers the top of the conversation.
      if (at.top < view.top + 60 || at.bottom > view.bottom - 24) box.scrollTop += at.top - view.top - box.clientHeight / 3;
      last.current = box.scrollTop;
      choose(false);
      if (tries > 1) requestAnimationFrame(() => reveal(range, tries - 1));
    },
    [scroller, choose],
  );

  return { away, latest, reveal };
}
