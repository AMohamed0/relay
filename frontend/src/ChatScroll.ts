// Keeps a conversation where the person expects it while it changes under them.
// At the end, it stays at the end as more is written. Anywhere else it stays on
// what they are reading, whatever is added, opened or first laid out around it.
// Web views differ in whether they keep a reader's place themselves, so it is
// done here for all of them.
import { useCallback, useEffect, useRef, useState } from "react";
import type { RefObject } from "react";

// How far from the end the way back is offered, in pixels.
const FAR = 120;
// How long after the last movement the scrolling counts as over, in milliseconds.
const CALM = 150;
// How many screens of the way to the end Jump to latest moves through. Any
// more is skipped at once, so a long way takes no longer than a short one.
const GLIDE = 1.5;

export function useStick(scroller: RefObject<HTMLDivElement | null>, column: RefObject<HTMLDivElement | null>) {
  const pinned = useRef(true);
  // held is the item the person's place is kept by, and where on screen it belongs.
  const held = useRef<{ item: Element; top: number } | null>(null);
  // last is where the conversation was scrolled to when it was last looked at,
  // lastHeight its viewport height then, and up whether it was moving up.
  const last = useRef(0);
  const lastHeight = useRef(0);
  const up = useRef(false);
  const calm = useRef(0);
  // glide is the animation frame of Jump to latest while it is under way, and done the timer that
  // finishes it in a window that is not being drawn.
  const glide = useRef(0);
  const done = useRef(0);
  const scrollFrame = useRef(0);
  const awayRef = useRef(false);
  const [away, setAwayState] = useState(false);
  const setAway = useCallback((next: boolean) => {
    if (awayRef.current === next) return;
    awayRef.current = next;
    setAwayState(next);
  }, []);

  // stop ends Jump to latest where it is, when the person scrolls or looks for something themselves.
  const stop = useCallback(() => {
    cancelAnimationFrame(glide.current);
    clearTimeout(done.current);
    glide.current = 0;
  }, []);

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
  // Returns the remaining distance to the bottom so callers avoid repeating DOM layout reads.
  const notice = useCallback((): number => {
    const box = scroller.current;
    if (!box) return 0;
    const top = box.scrollTop;
    const height = box.clientHeight;
    const grew = lastHeight.current > 0 && height > lastHeight.current;
    lastHeight.current = height;
    const left = box.scrollHeight - top - height;
    const moved = top - last.current;
    if (moved === 0) return left;
    // When the viewport grows (for instance, the composer shrinks or the window
    // gets taller), the browser clamps scrollTop down while the conversation
    // stays at the end. Keep pinning instead of reading that clamp as a scroll up.
    if (moved < 0 && grew && left <= 1) {
      last.current = top;
      if (held.current) held.current.top -= moved;
      return left;
    }
    // Jump to latest only ever moves down, and says where it put the conversation. Any move up is someone else's.
    if (moved < 0) stop();
    // Moving up means reading back. Moving down to the end, or being put there, means following again.
    // Even a one-pixel step can be the start of a trackpad gesture.
    pinned.current = left <= 0 || (moved > 0 && left <= 1);
    last.current = top;
    up.current = moved < 0;
    // The held item moved by as much as the person scrolled. Anything more is the layout's doing, and settle undoes it.
    if (held.current) held.current.top -= moved;
    return left;
  }, [scroller, stop]);

  // settle runs after every change of size, before the window paints: it goes
  // back to the end, or puts the held item back where it belongs.
  const settle = useCallback(() => {
    const box = scroller.current;
    if (!box) return;
    let left = notice();
    const now = held.current;
    if (pinned.current) {
      held.current = null;
      // Writing scrollTop during native scrolling can interrupt momentum. Jump to latest heads for the end as it moves.
      if (!glide.current && left > 0) {
        const bottom = Math.max(0, box.scrollHeight - box.clientHeight);
        box.scrollTop = bottom;
        last.current = bottom;
        left = 0;
      }
    } else if (now?.item.isConnected) {
      const edge = box.getBoundingClientRect().top;
      const moved = now.item.getBoundingClientRect().top - edge - now.top;
      if (Math.abs(moved) >= 1) {
        box.scrollTop += moved;
        // At either end the conversation cannot move that far. Where the item is now is where it stays.
        now.top = now.item.getBoundingClientRect().top - edge;
        const top = box.scrollTop;
        last.current = top;
        left = box.scrollHeight - top - box.clientHeight;
      }
    } else {
      choose(false);
    }
    setAway(!pinned.current && left > FAR);
  }, [scroller, notice, choose, setAway]);

  useEffect(() => {
    const box = scroller.current;
    const inner = column.current;
    if (!box || !inner) return;
    lastHeight.current = box.clientHeight;
    const checkAnchor = () => {
      scrollFrame.current = 0;
      if (pinned.current) return;
      // An item that has left the screen cannot keep the place. Another one takes over.
      const { top: edge, bottom: end } = box.getBoundingClientRect();
      const place = held.current?.item.getBoundingClientRect();
      if (!place || place.bottom <= edge || place.top >= end) choose(up.current);
    };
    const onScroll = () => {
      const left = notice();
      setAway(!pinned.current && left > FAR);
      if (pinned.current) {
        held.current = null;
        if (scrollFrame.current) {
          cancelAnimationFrame(scrollFrame.current);
          scrollFrame.current = 0;
        }
        return;
      }
      if (!scrollFrame.current) scrollFrame.current = requestAnimationFrame(checkAnchor);
      clearTimeout(calm.current);
      calm.current = window.setTimeout(() => choose(false), CALM);
    };
    // The wheel says so at once: a slow scroll up must not be pulled back by text that is still arriving.
    const onWheel = (event: WheelEvent) => {
      if (event.deltaY !== 0) stop();
      if (event.deltaY < 0 && box.scrollTop > 0) pinned.current = false;
    };
    const observer = new ResizeObserver(settle);
    observer.observe(box);
    observer.observe(inner);
    box.addEventListener("scroll", onScroll, { passive: true });
    box.addEventListener("wheel", onWheel, { passive: true });
    // Dragging the scroll bar or a key that scrolls takes over from Jump to latest too.
    box.addEventListener("pointerdown", stop, { passive: true });
    box.addEventListener("keydown", stop);
    return () => {
      clearTimeout(calm.current);
      if (scrollFrame.current) cancelAnimationFrame(scrollFrame.current);
      scrollFrame.current = 0;
      stop();
      observer.disconnect();
      box.removeEventListener("scroll", onScroll);
      box.removeEventListener("wheel", onWheel);
      box.removeEventListener("pointerdown", stop);
      box.removeEventListener("keydown", stop);
    };
  }, [scroller, column, settle, choose, notice, stop, setAway]);

  // latest goes to the end of the conversation and follows it again. It moves there, quickly at
  // first and slowing into place, from at most a screen and a half away; with Reduce Motion it is
  // there at once. The end can move while it goes, as text arrives, so each frame heads for where
  // the end is then. The motion is drawn as often as the display refreshes.
  const latest = useCallback(() => {
    const box = scroller.current;
    if (!box) return;
    stop();
    pinned.current = true;
    held.current = null;
    setAway(false);
    const end = () => box.scrollHeight - box.clientHeight;
    const arrive = () => {
      stop();
      box.scrollTop = box.scrollHeight;
      last.current = box.scrollTop;
      lastHeight.current = box.clientHeight;
    };
    if (matchMedia("(prefers-reduced-motion: reduce)").matches || end() - box.scrollTop <= 1) return arrive();
    const reach = box.clientHeight * GLIDE;
    if (end() - box.scrollTop > reach) box.scrollTop = end() - reach;
    const from = box.scrollTop;
    // Long enough to follow with the eye, short enough not to wait for: about a quarter to two fifths of a second.
    const duration = 220 + Math.min(1, (end() - from) / reach) * 180;
    let start = 0;
    // Scroll events wait for the window to be drawn, so the glide checks for itself whether it was moved up.
    const taken = () => box.scrollTop < last.current - 0.5;
    const step = (now: number) => {
      if (taken()) return stop();
      if (!start) start = now;
      const t = Math.min(1, (now - start) / duration);
      if (t === 1) return arrive();
      box.scrollTop = from + (end() - from) * (1 - (1 - t) ** 3);
      last.current = box.scrollTop;
      glide.current = requestAnimationFrame(step);
    };
    last.current = box.scrollTop;
    glide.current = requestAnimationFrame(step);
    // A hidden window draws no frames, and the conversation must still end up at the end.
    done.current = window.setTimeout(() => {
      if (!glide.current) return;
      if (taken()) stop();
      else arrive();
    }, duration + 200);
  }, [scroller, stop]);

  // reveal brings a place in the text into view and stays there. Items between here and there take
  // their real height as they are first drawn, so the place is checked again over the next frames.
  const reveal = useCallback(
    (range: Range, tries = 4) => {
      const box = scroller.current;
      if (!box || !range.startContainer.isConnected) return;
      stop();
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
      lastHeight.current = box.clientHeight;
      choose(false);
      if (tries > 1) requestAnimationFrame(() => reveal(range, tries - 1));
    },
    [scroller, choose, stop],
  );

  return { away, latest, reveal, settle };
}
