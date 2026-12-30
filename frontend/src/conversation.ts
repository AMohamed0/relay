// One session's conversation as the window holds it.
//
// Go tells of changes many times a second while a provider writes. Each item
// is kept by its ID and has its own listeners, so a change to one item draws
// that item again and nothing else.
import { createContext, useCallback, useSyncExternalStore } from "react";
import type { Around, Item, Modes, Panel, State as Doing, Update, SlashCommand } from "../bindings/github.com/AMohamed0/relay/internal/chat";

export type { Item, Doing };
export type { Ask, Option, Question, Tool } from "../bindings/github.com/AMohamed0/relay/internal/chat";

const starting: Doing = { status: "", kind: "", message: "", sinceMs: 0 };
const none: string[] = [];

// The list of top-level items, the provider's state, and "any change at all" each have a key of their own.
// An item's key is its ID, and the helpers under a step are listed at "under:" and the step's ID.
const COMMANDS = "commands";
const MODES = "modes";
const AROUND = "around";
const PANEL = "panel";
const LIST = "\u0000list";
const DOING = "\u0000doing";
const NEWS = "\u0000news";
const ANY = "\u0000any";
const under = (id: string) => "\u0000under:" + id;

function same(a: Item, b: Item): boolean {
  return a.kind === b.kind && a.text === b.text && a.done === b.done && a.parent === b.parent && a.atMs === b.atMs && a.tookMs === b.tookMs && JSON.stringify(a.tool) === JSON.stringify(b.tool) && JSON.stringify(a.ask) === JSON.stringify(b.ask) && JSON.stringify(a.card) === JSON.stringify(b.card) && JSON.stringify(a.tasks) === JSON.stringify(b.tasks);
}

// A reply that has just been finished, a new ask and a new notice are worth reading out. Text that is
// still being written is not: it changes many times a second.
function newsworthy(item: Item, old: Item | undefined): boolean {
  if (item.kind === "text") return item.done && !old?.done && item.text.trim() !== "";
  if (item.kind === "ask") return !old && !item.ask?.answer;
  return item.kind === "notice" && !old;
}

function sameOrder(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((id, i) => id === b[i]);
}

export class Conversation {
  private items = new Map<string, Item>();
  // Every item's ID in the order it first appeared.
  private order: string[] = [];
  private top: string[] = none;
  private nested = new Map<string, string[]>();
  commands: SlashCommand[] = [];
  // modes is the provider's mode and the modes it offers, once it has said.
  modes: Modes | null = null;
  // around is what the provider's terminal shows around its message box.
  around: Around | null = null;
  // panel is the provider's command screen that is open, if one is.
  panel: Panel | null = null;
  private doing: Doing = starting;
  private listeners = new Map<string, Set<() => void>>();
  // told is false until Go has sent the conversation once.
  private told = false;
  // news is the newest item worth reading out to someone who cannot see the window.
  private news: Item | null = null;

  on(key: string, listener: () => void): () => void {
    let set = this.listeners.get(key);
    if (!set) this.listeners.set(key, (set = new Set()));
    set.add(listener);
    return () => {
      set.delete(listener);
      if (set.size === 0) this.listeners.delete(key);
    };
  }

  // onChange hears of every change, once for each batch Go sends.
  onChange(listener: () => void): () => void {
    return this.on(ANY, listener);
  }

  item(id: string): Item | undefined {
    return this.items.get(id);
  }
  list(): string[] {
    return this.top;
  }
  under(id: string): string[] {
    return this.nested.get(id) ?? none;
  }
  state(): Doing {
    return this.doing;
  }
  known(): boolean {
    return this.told;
  }
  latestNews(): Item | null {
    return this.news;
  }
  get size(): number {
    return this.order.length;
  }
  // all lists every item in order, for whoever reads the whole conversation.
  all(): Item[] {
    return this.order.map((id) => this.items.get(id)!);
  }

  // apply takes one batch of changes and tells only the listeners of what changed.
  apply(updates: Update[]) {
    const dirty = new Set<string>([ANY]);
    let moved = false;
    for (const update of updates) {
      if (update.snapshot || update.commands) {
        this.commands = update.snapshot?.commands ?? update.commands ?? [];
        dirty.add(COMMANDS);
      }
      if (update.snapshot || update.around) {
        this.around = update.snapshot ? (update.snapshot.around ?? null) : update.around!;
        dirty.add(AROUND);
      }
      if (update.snapshot || update.panel) {
        const next = update.snapshot ? update.snapshot.panel : update.panel;
        this.panel = next?.command ? next : null;
        dirty.add(PANEL);
      }
      if (update.snapshot || update.modes) {
        this.modes = update.snapshot ? (update.snapshot.modes ?? null) : update.modes!;
        dirty.add(MODES);
      }
      if (update.snapshot) {
        if (!this.told) dirty.add(DOING);
        this.told = true;
        const before = this.items;
        this.items = new Map();
        this.order = [];
        for (const item of update.snapshot.items ?? []) {
          const old = before.get(item.id);
          // An item that did not change keeps its object, so nothing draws it again.
          const kept = old && same(old, item) ? old : item;
          if (kept !== old) dirty.add(item.id);
          if (!this.items.has(item.id)) this.order.push(item.id);
          this.items.set(item.id, kept);
        }
        moved = true;
        this.setState(update.snapshot.state, dirty);
      } else if (update.item) {
        const item = update.item;
        const old = this.items.get(item.id);
        if (!old) {
          this.order.push(item.id);
          moved = true;
        } else if (old.parent !== item.parent) {
          moved = true;
        }
        this.items.set(item.id, item);
        dirty.add(item.id);
        if (newsworthy(item, old)) {
          this.news = item;
          dirty.add(NEWS);
        }
      } else if (update.append) {
        const { id, text, output } = update.append;
        const old = this.items.get(id);
        if (!old) continue;
        const next = { ...old };
        if (text) next.text = old.text + text;
        if (output && old.tool) next.tool = { ...old.tool, output: old.tool.output + output };
        this.items.set(id, next);
        dirty.add(id);
      } else if (update.state) {
        this.setState(update.state, dirty);
      }
    }
    if (moved) this.arrange(dirty);
    for (const key of dirty) for (const listener of [...(this.listeners.get(key) ?? [])]) listener();
  }

  private setState(next: Doing, dirty: Set<string>) {
    const now = this.doing;
    if (now.status === next.status && now.kind === next.kind && now.message === next.message && now.sinceMs === next.sinceMs) return;
    this.doing = next;
    dirty.add(DOING);
  }

  // arrange works out which items stand in the conversation and which sit under a helper's step.
  // A list that did not change keeps its array, so its listeners are left alone.
  private arrange(dirty: Set<string>) {
    const top: string[] = [];
    const nested = new Map<string, string[]>();
    for (const id of this.order) {
      const parent = this.items.get(id)!.parent;
      // An item whose step is not here stands in the conversation, so it is never lost.
      if (parent && parent !== id && this.items.has(parent)) {
        const list = nested.get(parent);
        if (list) list.push(id);
        else nested.set(parent, [id]);
      } else {
        top.push(id);
      }
    }
    if (!sameOrder(top, this.top)) {
      this.top = top;
      dirty.add(LIST);
    }
    for (const id of new Set([...nested.keys(), ...this.nested.keys()])) {
      const next = nested.get(id) ?? none;
      const now = this.nested.get(id) ?? none;
      if (sameOrder(next, now)) nested.set(id, now);
      else dirty.add(under(id));
      if (next.length === 0) nested.delete(id);
    }
    this.nested = nested;
  }
}

function useKey<T>(conversation: Conversation, key: string, read: () => T): T {
  const subscribe = useCallback((listener: () => void) => conversation.on(key, listener), [conversation, key]);
  return useSyncExternalStore(subscribe, read);
}

export function useAround(conversation: Conversation) {
  return useKey(conversation, AROUND, () => conversation.around);
}

export function useCommandPanel(conversation: Conversation) {
  return useKey(conversation, PANEL, () => conversation.panel);
}

export function useOffered(conversation: Conversation) {
  return useKey(conversation, MODES, () => conversation.modes);
}

export function useCommands(conversation: Conversation) {
  return useKey(conversation, COMMANDS, () => conversation.commands);
}

export function useItem(conversation: Conversation, id: string): Item | undefined {
  return useKey(conversation, id, () => conversation.item(id));
}
export function useList(conversation: Conversation): string[] {
  return useKey(conversation, LIST, () => conversation.list());
}
export function useUnder(conversation: Conversation, id: string): string[] {
  return useKey(conversation, under(id), () => conversation.under(id));
}
export function useDoing(conversation: Conversation): Doing {
  return useKey(conversation, DOING, () => conversation.state());
}
// useKnown says whether Go has sent the conversation yet.
export function useKnown(conversation: Conversation): boolean {
  return useKey(conversation, DOING, () => conversation.known());
}
export function useNews(conversation: Conversation): Item | null {
  return useKey(conversation, NEWS, () => conversation.latestNews());
}

// Viewing is what an answer needs to reach the provider: the open view, and the provider's name for the wording.
// refusals counts the answers the provider's side turned down, so a card that waits on one can be used again.
export const Viewing = createContext({ view: "", name: "", refusals: 0 });

// Finding is the text Find in Session looks for, in lower case, or nothing. A folded part that
// holds a match opens while it is looked for, so nothing found stays hidden.
export const Finding = createContext("");
