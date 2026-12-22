// When the person was last here, so that Home can say what happened since.
//
// Being here is moving the pointer, scrolling, typing, or bringing the window to
// the front. That covers every way to leave: another app, the lock screen, a lid
// closed, or Relay quit.
const key = "relay.away.v1";

// long is how long a break has to be before it counts as having left.
const long = 5 * 60_000;
// Being here is written down at most this often.
const often = 15_000;

// here is when the person last did something in the window. owed is the moment they left, for as
// long as they have not seen what happened after it. Zero means there is none.
type Kept = { here: number; owed: number };

function read(): Kept {
  try {
    const raw = JSON.parse(localStorage.getItem(key) ?? "{}") as Partial<Kept> | null;
    const time = (value: unknown) => (typeof value === "number" && value > 0 && value <= Date.now() ? value : 0);
    return { here: time(raw?.here), owed: time(raw?.owed) };
  } catch {
    return { here: 0, owed: 0 };
  }
}

const kept = read();
let saved = 0;

function save() {
  saved = Date.now();
  try {
    localStorage.setItem(key, JSON.stringify(kept));
  } catch {
    // Without storage, only what happens while the window stays open is told.
  }
}

// arrive notes that the person is here now, and returns when they had left if they were away. At
// launch, a break they came back from without seeing Home still counts.
export function arrive(launch = false): number {
  const now = Date.now();
  const away = kept.here > 0 && now - kept.here >= long;
  const since = away ? kept.owed || kept.here : launch ? kept.owed : 0;
  kept.here = now;
  if (since) kept.owed = since;
  if (since || now - saved >= often) save();
  return since;
}

// caughtUp says the person has seen what happened while they were away.
export function caughtUp() {
  if (!kept.owed) return;
  kept.owed = 0;
  save();
}

// watch calls back with the moment the person left, each time they return.
export function watch(back: (since: number) => void) {
  const here = () => {
    const since = arrive();
    if (since) back(since);
  };
  for (const event of ["pointermove", "pointerdown", "keydown", "wheel"]) window.addEventListener(event, here, { capture: true, passive: true });
  window.addEventListener("focus", here);
}
