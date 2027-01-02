// One session's conversation as the window holds it.
//
// Go tells of changes many times a second while a provider writes. Each item
// is kept by its ID and has its own listeners, so a change to one item draws
// that item again and nothing else.
import { createContext, useCallback, useSyncExternalStore } from "react";
import type { Around, Ask, Card, Item, Modes, Panel, State as Doing, Task, Tool, Update, SlashCommand } from "../bindings/github.com/AMohamed0/relay/internal/chat";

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
const PENDING = "\u0000pending";
const ANY = "\u0000any";
const under = (id: string) => "\u0000under:" + id;

let pendingSeq = 0;

function sameStrings(a?: string[] | null, b?: string[] | null): boolean {
  if (a === b) return true;
  if (!a || !b || a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return false;
  return true;
}

function sameTool(a?: Tool | null, b?: Tool | null): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return (
    a.verb === b.verb &&
    a.title === b.title &&
    a.output === b.output &&
    a.diff === b.diff &&
    a.added === b.added &&
    a.removed === b.removed &&
    a.status === b.status &&
    a.agentType === b.agentType &&
    a.progress === b.progress &&
    a.tokens === b.tokens &&
    a.toolsUsed === b.toolsUsed &&
    sameStrings(a.images, b.images)
  );
}

function sameAsk(a?: Ask | null, b?: Ask | null): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  if (
    a.kind !== b.kind ||
    a.title !== b.title ||
    a.detail !== b.detail ||
    a.heading !== b.heading ||
    a.note !== b.note ||
    a.diff !== b.diff ||
    a.prompt !== b.prompt ||
    a.reason !== b.reason ||
    a.answer !== b.answer
  ) {
    return false;
  }
  const ao = a.options ?? [];
  const bo = b.options ?? [];
  if (ao.length !== bo.length) return false;
  for (let i = 0; i < ao.length; i++) {
    if (ao[i].id !== bo[i].id || ao[i].label !== bo[i].label || ao[i].hint !== bo[i].hint || ao[i].style !== bo[i].style || ao[i].default !== bo[i].default || ao[i].key !== bo[i].key) {
      return false;
    }
  }
  const aq = a.questions ?? [];
  const bq = b.questions ?? [];
  if (aq.length !== bq.length) return false;
  for (let i = 0; i < aq.length; i++) {
    if (aq[i].id !== bq[i].id || aq[i].header !== bq[i].header || aq[i].text !== bq[i].text || aq[i].many !== bq[i].many) return false;
    const aqo = aq[i].options ?? [];
    const bqo = bq[i].options ?? [];
    if (aqo.length !== bqo.length) return false;
    for (let j = 0; j < aqo.length; j++) {
      if (aqo[j].id !== bqo[j].id || aqo[j].label !== bqo[j].label || aqo[j].hint !== bqo[j].hint) return false;
    }
  }
  return true;
}

function sameCard(a?: Card | null, b?: Card | null): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  if (a.title !== b.title || a.lead !== b.lead || a.body !== b.body) return false;
  return JSON.stringify(a) === JSON.stringify(b);
}

function sameTasks(a?: Task[] | null, b?: Task[] | null): boolean {
  if (a === b) return true;
  if (!a || !b || a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    if (a[i].text !== b[i].text || a[i].state !== b[i].state) return false;
  }
  return true;
}

function same(a: Item, b: Item): boolean {
  return (
    a.kind === b.kind &&
    a.text === b.text &&
    a.done === b.done &&
    a.parent === b.parent &&
    a.warn === b.warn &&
    a.atMs === b.atMs &&
    a.tookMs === b.tookMs &&
    sameTool(a.tool, b.tool) &&
    sameAsk(a.ask, b.ask) &&
    sameCard(a.card, b.card) &&
    sameTasks(a.tasks, b.tasks)
  );
}

// A reply that has just been finished, a new ask and a new notice are worth reading out. Text that is
// still being written is not: it changes many times a second.
function newsworthy(item: Item, old: Item | undefined): boolean {
  if (item.kind === "text") return item.done && !old?.done && item.text.trim() !== "";
  if (item.kind === "ask") return !old && !item.ask?.answer;
  return item.kind === "notice" && !old;
}

function sameOrder(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return false;
  return true;
}

type PendingMessage = {
  id: string;
  text: string;
  hasAttachments: boolean;
  baselineUsers: number;
  item: Item;
};

function matchesPending(p: PendingMessage, incoming: Item): boolean {
  const got = incoming.text.trim();
  if (got === p.text) return true;
  if (p.hasAttachments && (!p.text || got.includes(p.text))) return true;
  return false;
}

export class Conversation {
  private items = new Map<string, Item>();
  // Every authoritative item's ID in the order it first appeared.
  private order: string[] = [];
  // Optimistic local user messages awaiting provider echo, rendered at the end of top.
  private pending: PendingMessage[] = [];
  private top: string[] = none;
  private nested = new Map<string, string[]>();
  private openAskId = "";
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
  hasPending(): boolean {
    return this.pending.length > 0;
  }
  latestNews(): Item | null {
    return this.news;
  }
  openAsk(): Item | undefined {
    if (!this.openAskId) return undefined;
    const item = this.items.get(this.openAskId);
    return item && item.kind === "ask" && item.ask && !item.ask.answer ? item : undefined;
  }
  get size(): number {
    return this.order.length + this.pending.length;
  }
  // all lists every authoritative item in order, for whoever reads the whole conversation.
  all(): Item[] {
    return this.order.map((id) => this.items.get(id)!);
  }

  // addPending displays a sent user message immediately while waiting for the
  // provider CLI to echo the authoritative KindUser item back.
  addPending(text: string, hasAttachments = false): string {
    const id = "\u0000pending:" + ++pendingSeq;
    let baselineUsers = 0;
    for (const itemId of this.order) {
      if (this.items.get(itemId)?.kind === "user") baselineUsers++;
    }
    const item: Item = { id, kind: "user", text, done: true, atMs: Date.now() };
    this.pending.push({ id, text: text.trim(), hasAttachments, baselineUsers, item });
    this.items.set(id, item);
    const dirty = new Set<string>([ANY, PENDING, id]);
    this.arrange(dirty);
    this.notify(dirty);
    return id;
  }

  // removePending drops one optimistic user message (e.g. if sending failed).
  removePending(id: string) {
    const at = this.pending.findIndex((p) => p.id === id);
    if (at < 0) return;
    this.pending.splice(at, 1);
    this.items.delete(id);
    const dirty = new Set<string>([ANY, PENDING, id]);
    this.arrange(dirty);
    this.notify(dirty);
  }

  // clearPending drops all unacknowledged optimistic messages (e.g. after an async refusal).
  clearPending() {
    if (this.pending.length === 0) return;
    const dirty = new Set<string>([ANY, PENDING]);
    for (const p of this.pending) {
      this.items.delete(p.id);
      dirty.add(p.id);
    }
    this.pending = [];
    this.arrange(dirty);
    this.notify(dirty);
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
        this.openAskId = "";
        const incomingUsers: Item[] = [];
        for (const item of update.snapshot.items ?? []) {
          const old = before.get(item.id);
          // An item that did not change keeps its object, so nothing draws it again.
          const kept = old && same(old, item) ? old : item;
          if (kept !== old) dirty.add(item.id);
          if (!this.items.has(item.id)) this.order.push(item.id);
          this.items.set(item.id, kept);
          if (kept.kind === "user") incomingUsers.push(kept);
          if (kept.kind === "ask" && kept.ask && !kept.ask.answer) this.openAskId = kept.id;
        }
        if (this.pending.length > 0) {
          const remaining: PendingMessage[] = [];
          const matchedUserIndices = new Set<number>();
          for (const p of this.pending) {
            let matched = false;
            for (let i = p.baselineUsers; i < incomingUsers.length; i++) {
              if (!matchedUserIndices.has(i) && matchesPending(p, incomingUsers[i])) {
                matchedUserIndices.add(i);
                matched = true;
                break;
              }
            }
            if (matched) {
              dirty.add(p.id);
              dirty.add(PENDING);
            } else {
              remaining.push(p);
              this.items.set(p.id, p.item);
            }
          }
          this.pending = remaining;
        }
        moved = true;
        this.setState(update.snapshot.state, dirty);
      } else if (update.item) {
        const item = update.item;
        const old = this.items.get(item.id);
        if (!old) {
          this.order.push(item.id);
          moved = true;
          if (item.kind === "user" && this.pending.length > 0) {
            const matchIdx = this.pending.findIndex((p) => matchesPending(p, item));
            if (matchIdx >= 0) {
              const [removed] = this.pending.splice(matchIdx, 1);
              this.items.delete(removed.id);
              dirty.add(removed.id);
              dirty.add(PENDING);
            }
          }
        } else if (old.parent !== item.parent) {
          moved = true;
        }
        this.items.set(item.id, item);
        if (item.kind === "ask") {
          if (item.ask && !item.ask.answer) this.openAskId = item.id;
          else if (this.openAskId === item.id) this.recomputeOpenAsk();
        }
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
    this.notify(dirty);
  }

  private recomputeOpenAsk() {
    this.openAskId = "";
    for (let i = this.order.length - 1; i >= 0; i--) {
      const item = this.items.get(this.order[i]);
      if (item && item.kind === "ask" && item.ask && !item.ask.answer) {
        this.openAskId = item.id;
        return;
      }
    }
  }

  private notify(dirty: Set<string>) {
    for (const key of dirty) {
      const set = this.listeners.get(key);
      if (!set || set.size === 0) continue;
      for (const listener of [...set]) listener();
    }
  }

  private setState(next: Doing, dirty: Set<string>) {
    const now = this.doing;
    if (now.status === next.status && now.kind === next.kind && now.message === next.message && now.sinceMs === next.sinceMs && now.background === next.background) return;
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
    for (const p of this.pending) top.push(p.id);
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
export function usePending(conversation: Conversation): boolean {
  return useKey(conversation, PENDING, () => conversation.hasPending());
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
