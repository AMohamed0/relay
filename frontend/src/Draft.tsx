import { useEffect, useId, useRef, useState } from "react";
import type { ClipboardEvent, DragEvent, KeyboardEvent, RefObject } from "react";
import { Events } from "@wailsio/runtime";
import { Chats, Providers } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Attached, DraggedFiles, DroppedFiles, MessageBox } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Attachment, Draft } from "../bindings/github.com/AMohamed0/relay/internal/chat";
import { RelayFilesDragged, RelayFilesDropped } from "../bindings/events";
import { Icon } from "./icons";
import { message } from "./state";

type Content = Pick<Draft, "text" | "attachments">;
const empty: Content = { text: "", attachments: [] };
// Pastes are the long pastes a draft holds as placeholders, by placeholder. A
// map is never changed once a draft has it, so a step back finds it as it was.
type Pastes = ReadonlyMap<string, string>;
type Step = Content & { pastes?: Pastes };
// back and forth are what Undo and Redo bring back. kind and at say what the
// last change was and when, for the ones that belong in one step.
type Entry = { current: Content; history: Content[]; stash?: Content; stashPastes?: Pastes; pastes?: Pastes; back: Step[]; forth: Step[]; kind: string; at: number };
const drafts = new Map<string, Entry>();
const maxSteps = 100;

// remember keeps a draft as it is before it changes to next. Typing on without
// a pause is one step, and so are all the changes of one kind named by the caller.
function remember(entry: Entry, next: Content, kind: string) {
  const was = entry.current;
  const grown = next.text.length - was.text.length;
  if (next.text === was.text && next.attachments === was.attachments) return;
  const typed = !kind && next.attachments === was.attachments && Math.abs(grown) === 1;
  const now = Date.now();
  if (typed) kind = grown > 0 ? "typed" : "erased";
  if (!kind || kind !== entry.kind || (typed && now - entry.at > 1000)) {
    entry.back = [...entry.back, { ...was, pastes: entry.pastes }].slice(-maxSteps);
  }
  entry.forth = [];
  entry.kind = kind;
  entry.at = now;
}

// placeholder says how a provider's terminal shows a long paste in the box,
// or nothing when the paste is short enough to show whole. n counts the
// pastes of the draft so far, and same those of the same length.
function placeholder(provider: string, text: string, n: number, same: number): string {
  const lines = text.split("\n").length;
  if (provider === "claude" && (text.length > 800 || lines > 3)) return "[Pasted text #" + n + " +" + (lines - 1) + " lines]";
  if (provider === "codex" && text.length > 1000) return "[Pasted Content " + text.length + " chars]" + (same > 1 ? " #" + same : "");
  return "";
}
const noSkills: string[] = [];
const maxFiles = 12;
const maxHistory = 10;

function saved(key: string) {
  let entry = drafts.get(key);
  if (!entry) entry = { current: empty, history: [], back: [], forth: [], kind: "", at: 0 };
  drafts.delete(key);
  drafts.set(key, entry);
  if (drafts.size > 20) drafts.delete(drafts.keys().next().value!);
  return entry;
}

// recordSentDraft commits a sent draft to recall history and clears the stored
// box even if the originating form has already unmounted.
export function recordSentDraft(id: string, content: Content, was: Content = content) {
  const stored = saved(id);
  stored.pastes = undefined;
  stored.history = [content, ...stored.history].slice(0, maxHistory).map((draft, i) => (i === 0 ? draft : { ...draft, attachments: draft.attachments.filter((a) => !a.data) }));
  if (stored.current === was) stored.current = empty;
  stored.back = [];
  stored.forth = [];
}

function decodedBytes(data?: string): number {
  if (!data) return 0;
  const pad = data.endsWith("==") ? 2 : data.endsWith("=") ? 1 : 0;
  return Math.max(0, Math.floor((data.length * 3) / 4) - pad);
}

function encoded(blob: Blob, name: string) {
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result).split(",", 2)[1] ?? "");
    reader.onerror = () => reject(new Error("Could not read " + name + "."));
    reader.readAsDataURL(blob);
  });
}

function uniqueAttachmentName(name: string, used: Set<string>): string {
  const base = name.trim() || "attachment";
  if (!used.has(base)) {
    used.add(base);
    return base;
  }
  const dot = base.lastIndexOf(".");
  const stem = dot > 0 ? base.slice(0, dot) : base;
  const ext = dot > 0 ? base.slice(dot) : "";
  for (let n = 2; ; n++) {
    const candidate = `${stem}-${n}${ext}`;
    if (!used.has(candidate)) {
      used.add(candidate);
      return candidate;
    }
  }
}

function extractTransferFiles(transfer: DataTransfer | null | undefined): File[] {
  if (!transfer) return [];
  const raw: File[] = [];
  if (transfer.files && transfer.files.length > 0) {
    raw.push(...Array.from(transfer.files));
  } else if (transfer.items && transfer.items.length > 0) {
    for (const item of Array.from(transfer.items)) {
      if (item.kind === "file") {
        const file = item.getAsFile();
        if (file) raw.push(file);
      }
    }
  }
  const seen = new Set<string>();
  const unique: File[] = [];
  for (const file of raw) {
    const sig = `${file.name}:${file.size}:${file.type}:${file.lastModified}`;
    if (seen.has(sig)) continue;
    seen.add(sig);
    unique.push(file);
  }
  return unique;
}

function hasDraggedFiles(transfer: DataTransfer | null | undefined): boolean {
  if (!transfer) return false;
  if (Array.from(transfer.types ?? []).includes("Files")) return true;
  return Array.from(transfer.items ?? []).some((item) => item.kind === "file");
}

// Finder Cmd+C puts the filename in text/plain alongside the image file.
// Suppress that filename echo while preserving genuine text copied with an image.
function isFilenameEcho(pasted: string, files: File[]): boolean {
  const trimmed = pasted.trim();
  if (!trimmed) return true;
  const names = new Set(files.map((f) => f.name.trim()).filter(Boolean));
  const lines = trimmed.split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
  if (!lines.length) return true;
  return lines.every((line) => names.has(line) || line.startsWith("file://"));
}

// older reads a key as a step through the history: 1 for Up or Ctrl+P, -1
// for Down or Ctrl+N, and 0 for any other key.
function older(event: KeyboardEvent<HTMLTextAreaElement>): number {
  if (event.shiftKey || event.altKey || event.metaKey) return 0;
  if (event.ctrlKey) return event.key === "p" ? 1 : event.key === "n" ? -1 : 0;
  return event.key === "ArrowUp" ? 1 : event.key === "ArrowDown" ? -1 : 0;
}

// edge says whether the caret is on the draft's first line, for a step back,
// or its last, for a step forward. Anywhere else the key moves the caret, as
// it does in the terminals.
function edge(box: HTMLTextAreaElement, step: number): boolean {
  if (box.selectionStart !== box.selectionEnd) return false;
  return step > 0 ? !box.value.slice(0, box.selectionStart).includes("\n") : !box.value.slice(box.selectionEnd).includes("\n");
}

export function useDraft({ id, field, container, workspace, session = "", provider, disabled, problem, skills = noSkills, agents = noSkills }: {
  id: string;
  field: RefObject<HTMLTextAreaElement | null>;
  container?: RefObject<HTMLElement | null>;
  workspace: string;
  session?: string;
  provider: string;
  disabled: boolean;
  problem: (value: string) => void;
  skills?: string[];
  agents?: string[];
}) {
  const [stored] = useState(() => saved(id));
  const [current, update] = useState(stored.current);
  const [loading, load] = useState(false);
  const [dropping, setDropping] = useState(false);
  const [attachOpen, setAttachOpen] = useState(false);
  const [canCapture, setCanCapture] = useState(false);
  const [token, setToken] = useState<{ at: number; end: number; kind: string; query: string }>();
  const [files, setFiles] = useState<string[]>([]);
  const [active, setActive] = useState(0);
  const [historyAt, setHistoryAt] = useState(-1);
  const historyDraft = useRef<Content>(empty);
  const mountedId = useRef<string | null>(id);
  mountedId.current = id;
  useEffect(() => {
    mountedId.current = id;
    return () => { mountedId.current = null; };
  }, [id]);

  // What was typed into the provider before, in its own terminal or here,
  // read from the provider's own history. This session's own messages come
  // first, with what was attached to them.
  const [recalled, setRecalled] = useState<string[]>([]);
  const [search, setSearch] = useState<{ query: string; at: number }>();
  const seeker = useRef<HTMLInputElement>(null);
  const attachRef = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    let closed = false;
    if (!provider) return;
    Providers.History(workspace, session, provider).then((list) => {
      if (!closed) setRecalled(list ?? []);
    }, () => {
      if (!closed) setRecalled([]);
    });
    return () => { closed = true; };
  }, [workspace, session, provider]);

  useEffect(() => {
    let closed = false;
    Chats.CanCapture().then((ok) => {
      if (!closed) setCanCapture(!!ok);
    }, () => {
      if (!closed) setCanCapture(false);
    });
    return () => { closed = true; };
  }, []);

  useEffect(() => {
    if (!attachOpen) return;
    const onPointer = (event: MouseEvent) => {
      if (attachRef.current && !attachRef.current.contains(event.target as Node)) setAttachOpen(false);
    };
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.key === "Escape") setAttachOpen(false);
    };
    window.addEventListener("mousedown", onPointer);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("mousedown", onPointer);
      window.removeEventListener("keydown", onKey);
    };
  }, [attachOpen]);

  const past: Content[] = [...stored.history, ...recalled.filter((text) => !stored.history.some((own) => own.text === text)).map((text) => ({ text, attachments: [] }))];
  const found = search ? past.filter((one) => one.text.toLowerCase().includes(search.query.toLowerCase())).slice(0, 50) : [];
  const menuId = useId();
  const { text, attachments } = current;

  function store(next: Content, pastes = stored.pastes, kind = "") {
    remember(stored, next, kind);
    stored.pastes = pastes;
    stored.current = next;
    update(next);
  }
  function setText(text: string, pastes = stored.pastes) {
    store({ ...stored.current, text }, pastes);
    setHistoryAt(-1);
    const end = field.current?.selectionStart ?? text.length;
    updateToken(text, end);
  }
  function read(): string {
    return stored.current.text;
  }
  // write changes only the text, as dictation does: it opens no menu. All that
  // is written as one kind is undone together.
  function write(text: string, kind = "") {
    store({ ...stored.current, text }, stored.pastes, kind);
  }

  // undo goes back to before the last change of the text or the attachments.
  // The browser's own Undo knows only what was typed, and not what Relay put
  // in the box: long pastes, files and dictated words.
  function undo(again: boolean) {
    const from = again ? stored.forth : stored.back;
    const was = stored.current;
    let next = from.pop();
    while (next && next.text === was.text && next.attachments === was.attachments) next = from.pop();
    if (!next) return;
    (again ? stored.back : stored.forth).push({ ...was, pastes: stored.pastes });
    const { pastes, ...content } = next;
    stored.pastes = pastes;
    stored.kind = "";
    stored.current = content;
    update(content);
    setHistoryAt(-1);
    setToken(undefined);
    if (content.text === was.text) return;
    // The caret goes to the end of what changed.
    const [a, b] = [was.text, content.text];
    const most = Math.min(a.length, b.length);
    let start = 0;
    while (start < most && a[start] === b[start]) start++;
    let end = 0;
    while (end < most - start && a[a.length - 1 - end] === b[b.length - 1 - end]) end++;
    const at = b.length - end;
    requestAnimationFrame(() => field.current?.setSelectionRange(at, at));
  }
  const undoing = useRef(undo);
  undoing.current = undo;
  // Undo and Redo picked from the menu bar come as a change about to be made.
  useEffect(() => {
    const before = (event: InputEvent) => {
      const box = field.current;
      if (!box || event.target !== box || !event.inputType.startsWith("history")) return;
      event.preventDefault();
      if (!box.readOnly) undoing.current(event.inputType === "historyRedo");
    };
    document.addEventListener("beforeinput", before);
    return () => document.removeEventListener("beforeinput", before);
  }, [field]);
  function updateToken(text: string, end: number) {
    const left = text.slice(0, end);
    const word = /(?:^|\s)([@$])([^\s@$]*)$/.exec(left);
    if (!word || (word[1] === "$" && provider !== "codex")) {
      setToken(undefined);
      return;
    }
    setToken({ at: end - word[2].length - 1, end, kind: word[1], query: word[2] });
  }

  useEffect(() => {
    setActive(0);
    setFiles([]);
    if (!token || disabled || token.kind !== "@") return;
    let closed = false;
    const timer = window.setTimeout(() => {
      Providers.ComposerFiles(workspace, session, token.query).then((list) => {
        if (!closed) setFiles(list ?? []);
      }, () => {
        if (!closed) setFiles([]);
      });
    }, 100);
    return () => { closed = true; window.clearTimeout(timer); };
  }, [workspace, session, token, disabled]);

  const query = token?.query.toLowerCase() ?? "";
  const matches = !token ? [] : token.kind === "$"
    ? skills.filter((name) => name.toLowerCase().includes(query)).slice(0, 18).map((name) => ({ name, kind: "skill" }))
    : [
      ...agents.filter((name) => ("agent-" + name.toLowerCase()).includes(query)).map((name) => ({ name, kind: "agent" })),
      ...files.map((name) => ({ name, kind: "mention" })),
    ].slice(0, 18);
  const selectedIndex = Math.min(active, matches.length - 1);
  const selected = menuId + "-" + selectedIndex;
  useEffect(() => {
    document.getElementById(selected)?.scrollIntoView({ block: "nearest" });
  }, [selected]);

  function addReference({ name, kind }: { name: string; kind: string }) {
    if (!token || attachments.length >= maxFiles) {
      problem("A message takes up to " + maxFiles + " attachments.");
      return;
    }
    const item = { kind, name, ...(kind === "mention" ? { path: name } : {}) };
    const next = text.slice(0, token.at) + text.slice(token.end);
    const exists = attachments.some((a) => a.kind === item.kind && a.name === item.name);
    store({ text: next, attachments: exists ? attachments : [...attachments, item] });
    const position = token.at;
    setToken(undefined);
    field.current?.focus();
    requestAnimationFrame(() => field.current?.setSelectionRange(position, position));
  }

  const disabledRef = useRef(disabled);
  disabledRef.current = disabled;

  function appendAttachments(originId: string, additions: Attachment[], why = "") {
    const target = saved(originId);
    const existing = target.current.attachments;
    const taken = additions.slice(0, Math.max(0, maxFiles - existing.length));
    const usedNames = new Set(existing.map((a) => a.name));
    const named = taken.map((att) => (att.kind === "mention" ? att : { ...att, name: uniqueAttachmentName(att.name, usedNames) }))
      .filter((att) => att.kind !== "mention" || !usedNames.has(att.name));
    const next = { ...target.current, attachments: [...existing, ...named] };
    if (named.length) {
      remember(target, next, "");
      target.current = next;
    }
    if (mountedId.current !== originId) return;
    if (named.length) update(next);
    problem(why || (taken.length < additions.length ? "A message takes up to " + maxFiles + " attachments." : ""));
    field.current?.focus();
  }

  // take attaches what ask comes back with to the draft it was asked for, even
  // when another is on the screen by then. One is asked at a time, so that
  // each knows how much room is left.
  const line = useRef<Promise<void>>(Promise.resolve());
  const waiting = useRef(0);
  const place = useRef({ workspace, session });
  place.current = { workspace, session };
  function take(ask: (box: MessageBox) => Promise<Attached | null>) {
    const originId = id;
    const from = place.current;
    waiting.current++;
    load(true);
    line.current = line.current.then(async () => {
      try {
        const held = saved(originId).current.attachments;
        const got = await ask({ ...from, count: held.length, bytes: held.reduce((n, a) => n + decodedBytes(a.data), 0) });
        if (got && (got.attachments?.length || got.problem)) appendAttachments(originId, got.attachments ?? [], got.problem);
      } catch (error) {
        if (mountedId.current === originId) problem(message(error));
      } finally {
        waiting.current--;
        if (!waiting.current && mountedId.current === originId) {
          load(false);
          field.current?.focus();
        }
      }
    });
  }
  const taking = useRef(take);
  taking.current = take;

  // Files are dragged over the window and dropped on it outside the page's
  // view, so the window says where they are.
  useEffect(() => {
    const under = (at: { x: number; y: number }) => {
      const zone = (container?.current ?? field.current)?.closest(".pane, .blank") ?? container?.current;
      if (!zone) return false;
      const rect = zone.getBoundingClientRect();
      return at.x >= rect.left && at.x <= rect.right && at.y >= rect.top && at.y <= rect.bottom;
    };
    const dragged = Events.On(RelayFilesDragged, (event) => {
      const at = event.data as DraggedFiles | undefined;
      setDropping(!!at?.over && !disabledRef.current && under(at));
    });
    const dropped = Events.On(RelayFilesDropped, (event) => {
      const at = event.data as DroppedFiles | undefined;
      setDropping(false);
      if (!at || !under(at)) return;
      if (disabledRef.current) problem("This session can't take files right now.");
      else taking.current((box) => Chats.TakeDrop(box, at.drop));
    });
    return () => { dragged(); dropped(); };
  }, [container, field]);

  // addFiles attaches files of which the page holds only the contents.
  function addFiles(incoming: File[]) {
    for (const file of incoming) take(async (box) => Chats.AttachBytes(box, file.name, await encoded(file, file.name)));
  }

  function captureScreenshot() {
    setAttachOpen(false);
    take(async (box) => {
      const result = await Chats.CaptureScreenshot(box);
      return result.attachment ? { attachments: [result.attachment] } : null;
    });
  }

  function paste(event: ClipboardEvent) {
    if (disabled) return;
    const files = extractTransferFiles(event.clipboardData);
    const pasted = event.clipboardData.getData("text/plain");
    if (files.length || !pasted) {
      // The window reads the clipboard itself, as it knows where a file is and
      // gets pictures the page is not given. Text next to a picture is pasted too.
      const only = isFilenameEcho(pasted, files);
      const trusted = event.nativeEvent.isTrusted;
      if (only) event.preventDefault();
      take(async (box) => {
        // Only a paste the person made reads the clipboard.
        const got: Attached = trusted ? await Chats.PasteFiles(box) : {};
        if (!got.attachments?.length && !got.problem) addFiles(files);
        return got;
      });
      if (only) return;
    }
    if (field.current?.readOnly) return event.preventDefault();
    // A long paste is held in the box as the provider's terminal shows it,
    // and sent whole.
    const pastes = stored.pastes ?? new Map<string, string>();
    const same = [...pastes.values()].filter((one) => one.length === pasted.length).length + 1;
    const shown = !pasted ? "" : placeholder(provider, pasted.replace(/\r\n?/g, "\n"), pastes.size + 1, same);
    if (!shown || !field.current) return;
    event.preventDefault();
    const box = field.current;
    const at = box.selectionStart + shown.length;
    setText(text.slice(0, box.selectionStart) + shown + text.slice(box.selectionEnd), new Map(pastes).set(shown, pasted.replace(/\r\n?/g, "\n")));
    requestAnimationFrame(() => box.setSelectionRange(at, at));
  }

  // whole is text of the draft with every long paste put back in full.
  function whole(text: string): string {
    let full = text;
    for (const [shown, pasted] of stored.pastes ?? []) full = full.split(shown).join(pasted);
    return full;
  }

  function dragOver(event: DragEvent) {
    if (disabled || !hasDraggedFiles(event.dataTransfer)) return;
    event.preventDefault();
    event.stopPropagation();
    event.dataTransfer.dropEffect = "copy";
    if (!dropping) setDropping(true);
  }

  function dragLeave(event: DragEvent) {
    if (!dropping) return;
    const next = event.relatedTarget as Node | null;
    if (next && event.currentTarget.contains(next)) return;
    setDropping(false);
  }

  function drop(event: DragEvent) {
    setDropping(false);
    if (disabled || !hasDraggedFiles(event.dataTransfer)) return;
    event.preventDefault();
    event.stopPropagation();
    addFiles(extractTransferFiles(event.dataTransfer));
  }

  function key(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return true;
    const box = event.currentTarget;
    // Cmd+Z, and Ctrl+Z and the terminals' Ctrl+_ as well. Shift+Z is Redo.
    const z = event.key.toLowerCase() === "z" && event.metaKey !== event.ctrlKey;
    if (!event.altKey && (z || (event.ctrlKey && !event.metaKey && event.key === "_"))) {
      event.preventDefault();
      if (!box.readOnly) undo(z && event.shiftKey);
      return true;
    }
    // Backspace takes a long paste out whole, as in the terminals.
    if (event.key === "Backspace" && box.selectionStart === box.selectionEnd && stored.pastes?.size) {
      const before = text.slice(0, box.selectionStart);
      const held = [...stored.pastes.keys()].find((shown) => before.endsWith(shown));
      if (held) {
        event.preventDefault();
        const at = box.selectionStart - held.length;
        setText(before.slice(0, at) + text.slice(box.selectionStart), new Map([...stored.pastes].filter(([shown]) => shown !== held)));
        requestAnimationFrame(() => box.setSelectionRange(at, at));
        return true;
      }
    }
    if (token && event.key === "Escape") {
      setToken(undefined);
    } else if (matches.length && (event.key === "ArrowDown" || event.key === "ArrowUp")) {
      const step = event.key === "ArrowDown" ? 1 : -1;
      setActive((active + step + matches.length) % matches.length);
    } else if (matches.length && (event.key === "Tab" || event.key === "Enter") && !event.shiftKey) {
      addReference(matches[selectedIndex]);
    } else if (provider === "claude" && event.ctrlKey && event.key === "s") {
      if (text || attachments.length) {
        stored.stash = current;
        stored.stashPastes = stored.pastes;
        store(empty, new Map());
      } else if (stored.stash) {
        store(stored.stash, stored.stashPastes?.size ? stored.stashPastes : stored.pastes);
        stored.stash = undefined;
        stored.stashPastes = undefined;
      }
    } else if (event.ctrlKey && !event.metaKey && !event.altKey && event.key === "r" && past.length && provider !== "antigravity") {
      // Ctrl+R searches back through the history, as in the terminals.
      historyDraft.current = current;
      setToken(undefined);
      setSearch({ query: "", at: 0 });
    } else if (older(event) !== 0 && past.length && (historyAt >= 0 || older(event) > 0) && edge(event.currentTarget, older(event))) {
      if (historyAt === -1) historyDraft.current = current;
      const next = Math.max(-1, Math.min(past.length - 1, historyAt + older(event)));
      setHistoryAt(next);
      store(next === -1 ? historyDraft.current : past[next]);
    } else {
      return false;
    }
    event.preventDefault();
    return true;
  }

  // sent keeps what was sent for recall. was is the draft it was sent from,
  // which is cleared from the box if it is still there.
  function sent(content: Content, clear = true, was: Content = content) {
    stored.pastes = undefined;
    stored.history = [content, ...stored.history].slice(0, maxHistory);
    // Keep the latest pasted media and all text drafts, without retaining
    // a separate large binary buffer for each history entry.
    stored.history = stored.history.map((draft, i) => i === 0 ? draft : { ...draft, attachments: draft.attachments.filter((a) => !a.data) });
    if (clear && stored.current === was) store(empty);
    stored.back = [];
    stored.forth = [];
    setHistoryAt(-1);
    setToken(undefined);
  }

  // leave closes the search. A prompt that was picked takes the place of the draft.
  function leave(picked?: Content) {
    setSearch(undefined);
    if (picked) store(picked);
    field.current?.focus();
  }
  function seek(event: KeyboardEvent<HTMLInputElement>) {
    if (!search || event.nativeEvent.isComposing) return;
    const step = (by: number) => setSearch({ ...search, at: Math.max(0, Math.min(found.length - 1, search.at + by)) });
    if (event.key === "Escape" || (event.ctrlKey && event.key === "c")) leave();
    else if (event.key === "Enter" || event.key === "Tab") leave(found[search.at]);
    else if (event.key === "ArrowUp" || (event.ctrlKey && event.key === "r")) step(1);
    else if (event.key === "ArrowDown" || (event.ctrlKey && event.key === "s")) step(-1);
    else return;
    event.preventDefault();
    event.stopPropagation();
  }
  const seekId = menuId + "-seek";
  useEffect(() => {
    if (search) seeker.current?.focus();
  }, [!!search]);
  useEffect(() => {
    if (search) document.getElementById(seekId + "-" + search.at)?.scrollIntoView({ block: "nearest" });
  }, [search, seekId]);
  const seeking = search && !disabled && (
    <div className="slash recall" onMouseDown={(event) => { if (event.target !== seeker.current) event.preventDefault(); }}>
      {found.length ? (
        <ul id={seekId} role="listbox" aria-label="Earlier prompts">
          {found.map((one, i) => (
            <li key={i + one.text} id={seekId + "-" + i} role="option" aria-selected={i === search.at} className={i === search.at ? "on" : undefined}
              onMouseMove={() => setSearch({ ...search, at: i })} onClick={() => leave(one)}>
              <span>{one.text}</span>
            </li>
          ))}
        </ul>
      ) : <p className="noresults">No earlier prompt holds that.</p>}
      <p className="slashhint">
        <label>
          reverse-i-search:
          <input ref={seeker} value={search.query} spellCheck={false} autoComplete="off" aria-label="Search earlier prompts" aria-controls={seekId}
            aria-activedescendant={found.length ? seekId + "-" + search.at : undefined}
            onChange={(event) => setSearch({ query: event.target.value, at: 0 })} onKeyDown={seek} onBlur={() => setSearch(undefined)} />
        </label>
        <span><i>enter accept</i><i>esc cancel</i></span>
      </p>
    </div>
  );

  const menu = seeking || (token && !disabled && !!matches.length && (
    <div className="slash references" onMouseDown={(event) => event.preventDefault()}>
      <ul id={menuId} aria-label={token.kind === "$" ? "Skills" : "Workspace files and agents"} role="listbox">
        {matches.map((reference, i) => (
          <li key={reference.kind + ":" + reference.name} id={menuId + "-" + i} role="option" aria-selected={i === selectedIndex} className={i === selectedIndex ? "on" : undefined}
            onMouseMove={() => setActive(i)} onClick={() => addReference(reference)}>
            <Icon name={reference.kind === "agent" ? "delegate" : "file"} /><span>{reference.kind === "agent" ? "agent-" + reference.name : reference.name}</span>
            {reference.kind === "agent" && <small>Subagent</small>}
          </li>
        ))}
      </ul>
    </div>
  ));
  const imageCount = attachments.reduce((n, file) => n + (file.kind === "image" ? 1 : 0), 0);
  let imageOrdinal = 0;
  const chips = !!attachments.length && (
    <ul className="draftfiles" aria-label="Attachments">
      {attachments.map((file, i) => {
        const preview = file.kind === "image" && file.data && file.mediaType ? `data:${file.mediaType};base64,${file.data}` : "";
        const ordinal = file.kind === "image" ? ++imageOrdinal : 0;
        const badge = imageCount > 1 && ordinal > 0 ? `#${ordinal}` : "";
        return (
          <li key={file.name + i} className={preview ? "img" : undefined}>
            {preview ? <img className="thumb" src={preview} alt={badge ? `Image ${ordinal}: ${file.name}` : file.name} /> : <Icon name="file" />}
            {badge && <em className="imgnum" aria-label={`Image ${ordinal}`}>{badge}</em>}
            <span title={file.kind === "copy" ? file.name + ": the agent opens a copy of it" : file.name}>{file.name}</span>
            <button type="button" aria-label={"Remove " + file.name} disabled={disabled}
              onClick={() => store({ ...stored.current, attachments: attachments.filter((_, index) => i !== index) })}><Icon name="x" /></button>
          </li>
        );
      })}
    </ul>
  );
  const picker = (
    <span className="attach" ref={attachRef}>
      <button type="button" className="mini" title="Add attachments" aria-label="Add attachments"
        aria-haspopup={canCapture ? "menu" : undefined} aria-expanded={canCapture ? attachOpen : undefined}
        disabled={disabled || loading}
        onClick={() => {
          if (canCapture) setAttachOpen((open) => !open);
          else take(Chats.ChooseFiles);
        }}><Icon name="attach" /></button>
      {canCapture && attachOpen && !disabled && (
        <div className="attachmenu" role="menu" aria-label="Add attachments">
          <button type="button" role="menuitem" onClick={() => { setAttachOpen(false); take(Chats.ChooseFiles); }}>
            <Icon name="file" />Choose files…
          </button>
          <button type="button" role="menuitem" onClick={() => captureScreenshot()}>
            <Icon name="camera" />Take screenshot
          </button>
        </div>
      )}
    </span>
  );
  const refMenu = token && !disabled && !!matches.length;
  const input = {
    onPaste: paste,
    onClick: () => { if (field.current) updateToken(text, field.current.selectionStart); },
    ...(refMenu && !seeking ? { "aria-expanded": true, "aria-controls": menuId, "aria-activedescendant": selected } : {}),
  };
  const dragProps = { onDragOver: dragOver, onDragLeave: dragLeave, onDrop: drop };
  return { current, setText, read, write, store, sent, loading, dropping, key, menu, chips, picker, input, blur: () => setToken(undefined), drop, dragProps, whole };
}
