// A stand-in for the Wails runtime, for looking at the window in a browser.
// Events go from the demo backend in desktop.ts straight to the page.
type Listener = (event: { name: string; data: unknown }) => void;
const listeners = new Map<string, Set<Listener>>();

export const Browser = {
  async OpenURL(url: string) {
    window.open(url, "_blank", "noopener,noreferrer");
  },
};

export const Events = {
  On(name: string, listener: Listener): () => void {
    if (!listeners.has(name)) listeners.set(name, new Set());
    listeners.get(name)!.add(listener);
    return () => listeners.get(name)?.delete(listener);
  },
  Emit(name: string, data?: unknown): Promise<void> {
    for (const listener of listeners.get(name) ?? []) listener({ name, data });
    return Promise.resolve();
  },
};
