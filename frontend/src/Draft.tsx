import { useEffect, useId, useRef, useState } from "react";
import type { ClipboardEvent, DragEvent, KeyboardEvent, RefObject } from "react";
import { Events } from "@wailsio/runtime";
import { Chats, Providers } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { DroppedFiles } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Attachment, Draft } from "../bindings/github.com/AMohamed0/relay/internal/chat";
import { RelayFilesDropped } from "../bindings/events";
import { Icon } from "./icons";
import { message } from "./state";

type Content = Pick<Draft, "text" | "attachments">;
const empty: Content = { text: "", attachments: [] };
// pastes are the long pastes a draft holds as placeholders, by placeholder.
const drafts = new Map<string, { current: Content; history: Content[]; stash?: Content; stashPastes?: Map<string, string>; pastes?: Map<string, string> }>();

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
const maxMedia = 6 * 1024 * 1024;
const maxHistory = 10;
export const maxDraftText = 32768;

function saved(key: string) {
  let entry = drafts.get(key);
  if (!entry) entry = { current: empty, history: [] };
  drafts.delete(key);
  drafts.set(key, entry);
  if (drafts.size > 20) drafts.delete(drafts.keys().next().value!);
  return entry;
}

const types: Record<string, string> = {
  "image/png": "image", "image/jpeg": "image", "image/gif": "image", "image/webp": "image",
  "image/bmp": "image", "image/tiff": "image", "image/svg+xml": "image",
  "application/pdf": "file", "text/plain": "file",
  "audio/wav": "audio", "audio/x-wav": "audio", "audio/mpeg": "audio", "audio/mp4": "audio", "audio/ogg": "audio", "audio/webm": "audio",
  "video/mp4": "video", "video/webm": "video", "video/quicktime": "video", "video/x-matroska": "video",
};

const extMedia: Record<string, string> = {
  png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", gif: "image/gif", webp: "image/webp",
  bmp: "image/bmp", tif: "image/tiff", tiff: "image/tiff", svg: "image/svg+xml",
  pdf: "application/pdf", txt: "text/plain", md: "text/plain", log: "text/plain", csv: "text/plain",
  wav: "audio/wav", mp3: "audio/mpeg", m4a: "audio/mp4", ogg: "audio/ogg",
  mp4: "video/mp4", webm: "video/webm", mov: "video/quicktime", mkv: "video/x-matroska",
};

function inferMediaType(file: File): string {
  if (file.type && types[file.type]) return file.type;
  const ext = file.name.split(".").pop()?.toLowerCase() ?? "";
  return extMedia[ext] ?? file.type;
}

function defaultFileName(mediaType: string): string {
  const ext = mediaType === "image/png" ? "png"
    : mediaType === "image/jpeg" ? "jpg"
    : mediaType === "image/gif" ? "gif"
    : mediaType === "image/webp" ? "webp"
    : mediaType === "application/pdf" ? "pdf"
    : mediaType === "text/plain" ? "txt"
    : "bin";
  return (mediaType.startsWith("image/") ? "pasted-image." : "attachment.") + ext;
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

// Convert macOS TIFF/BMP clipboard images into PNG when the browser can render them.
async function normalizeImage(file: File, mediaType: string, accepts: string[]): Promise<{ blob: Blob; mediaType: string; name: string }> {
  const baseName = file.name.trim() || defaultFileName(mediaType);
  if ((mediaType === "image/tiff" || mediaType === "image/bmp") && !accepts.includes(mediaType)) {
    try {
      const url = URL.createObjectURL(file);
      try {
        const img = await new Promise<HTMLImageElement>((resolve, reject) => {
          const el = new Image();
          el.onload = () => resolve(el);
          el.onerror = () => reject(new Error("decode failed"));
          el.src = url;
        });
        const canvas = document.createElement("canvas");
        canvas.width = img.naturalWidth || img.width;
        canvas.height = img.naturalHeight || img.height;
        const ctx = canvas.getContext("2d");
        if (ctx && canvas.width > 0 && canvas.height > 0) {
          ctx.drawImage(img, 0, 0);
          const png = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, "image/png"));
          if (png) {
            const pngName = baseName.replace(/\.(tiff?|bmp)$/i, "") + ".png";
            return { blob: png, mediaType: "image/png", name: pngName };
          }
        }
      } finally {
        URL.revokeObjectURL(url);
      }
    } catch {
      // Fall through so the unsupported-type message reports the original file.
    }
  }
  return { blob: file, mediaType, name: baseName };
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

export function acceptedTypes(provider: string): string[] {
  return Object.entries(types).filter(([mime]) =>
    provider === "codex" ? mime !== "application/pdf" && !mime.startsWith("video/") && !["image/bmp", "image/tiff", "image/svg+xml"].includes(mime)
    : provider === "claude" ? !mime.startsWith("audio/") && !mime.startsWith("video/") && !["image/bmp", "image/tiff", "image/svg+xml"].includes(mime)
    : true,
  ).map(([mime]) => mime);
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
  const filePicker = useRef<HTMLInputElement>(null);
  const menuId = useId();
  const { text, attachments } = current;

  function store(next: Content) {
    stored.current = next;
    update(next);
  }
  function setText(text: string) {
    store({ ...stored.current, text });
    setHistoryAt(-1);
    const end = field.current?.selectionStart ?? text.length;
    updateToken(text, end);
  }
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
    if (!token || attachments.length >= 12) {
      problem("A message can include up to 12 attachments.");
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

  const accepts = acceptedTypes(provider);
  const acceptsRef = useRef(accepts);
  acceptsRef.current = accepts;
  const disabledRef = useRef(disabled);
  disabledRef.current = disabled;

  function appendAttachments(originId: string, additions: Attachment[], rejectProblem?: string): boolean {
    const target = saved(originId);
    const isActive = mountedId.current === originId;
    if (rejectProblem && !additions.length) {
      if (isActive) problem(rejectProblem);
      return false;
    }
    const allowed = acceptsRef.current;
    const unsupported = additions.find((att) => !att.mediaType || !allowed.includes(att.mediaType));
    if (unsupported) {
      if (isActive) problem((unsupported.name || "That file") + " is not supported by this provider.");
      return false;
    }
    const existing = target.current.attachments;
    const totalBytes = existing.reduce((n, a) => n + decodedBytes(a.data), 0)
      + additions.reduce((n, a) => n + decodedBytes(a.data), 0);
    if (existing.length + additions.length > 12 || totalBytes > maxMedia) {
      if (isActive) problem("Use up to 12 attachments and 6 MB per message.");
      return false;
    }
    const usedNames = new Set(existing.map((a) => a.name));
    const named = additions.map((att) => ({ ...att, name: uniqueAttachmentName(att.name, usedNames) }));
    const next = { ...target.current, attachments: [...existing, ...named] };
    target.current = next;
    if (isActive) {
      update(next);
      problem(rejectProblem ?? "");
      field.current?.focus();
    }
    return true;
  }

  // Listen for native macOS file & floating screenshot thumbnail drops.
  useEffect(() => {
    const cancel = Events.On(RelayFilesDropped, (event) => {
      if (disabledRef.current) return;
      const payload = event.data as DroppedFiles | undefined;
      if (!payload) return;
      const zone = (container?.current?.closest(".pane, .blank") as HTMLElement | null) ?? container?.current ?? (field.current?.closest(".pane, .blank, .composer") as HTMLElement | null);
      if (zone && (payload.x > 0 || payload.y > 0)) {
        const rect = zone.getBoundingClientRect();
        if (payload.x < rect.left || payload.x > rect.right || payload.y < rect.top || payload.y > rect.bottom) {
          return;
        }
      }
      const list = (payload.attachments ?? []).filter((a) => a && a.data);
      if (!list.length && !payload.problem) return;
      appendAttachments(id, list, payload.problem);
    });
    return () => { cancel(); };
  }, [id, container, field]);

  async function addFiles(incoming: File[]) {
    if (!incoming.length || disabled || loading) return;
    const originId = id;
    load(true);
    try {
      const normalized = await Promise.all(incoming.map((file) => normalizeImage(file, inferMediaType(file), acceptsRef.current)));
      const unsupported = normalized.find((item) => !item.mediaType || !acceptsRef.current.includes(item.mediaType));
      if (unsupported) {
        if (mountedId.current === originId) problem(unsupported.name + " is not supported by this provider.");
        return;
      }
      const existing = saved(originId).current.attachments;
      if (existing.length + normalized.length > 12 || existing.reduce((n, a) => n + decodedBytes(a.data), 0) + normalized.reduce((n, f) => n + f.blob.size, 0) > maxMedia) {
        if (mountedId.current === originId) problem("Use up to 12 attachments and 6 MB per message.");
        return;
      }
      const additions = await Promise.all(normalized.map(async (item): Promise<Attachment> => ({
        name: item.name,
        kind: types[item.mediaType],
        mediaType: item.mediaType,
        data: await encoded(item.blob, item.name),
      })));
      appendAttachments(originId, additions);
    } catch (error) {
      if (mountedId.current === originId) problem(message(error));
    } finally {
      if (mountedId.current === originId) {
        load(false);
        field.current?.focus();
      }
    }
  }

  async function captureScreenshot() {
    if (disabled || loading) return;
    setAttachOpen(false);
    const originId = id;
    load(true);
    try {
      const result = await Chats.CaptureScreenshot();
      if (result.canceled || !result.attachment) {
        return;
      }
      // Attach strictly to the originating draft; never attach to a different
      // session if the person switched chats during capture, and never send.
      if (mountedId.current !== originId) {
        return;
      }
      appendAttachments(originId, [result.attachment]);
    } catch (error) {
      if (mountedId.current === originId) problem(message(error));
    } finally {
      if (mountedId.current === originId) {
        load(false);
        field.current?.focus();
      }
    }
  }

  function paste(event: ClipboardEvent) {
    if (disabled) return;
    const files = extractTransferFiles(event.clipboardData);
    const pasted = event.clipboardData.getData("text/plain");
    if (files.length) {
      const suppressText = isFilenameEcho(pasted, files);
      if (suppressText) {
        event.preventDefault();
        void addFiles(files);
        return;
      }
      // Image plus real text: attach the image and allow the text to paste normally.
      void addFiles(files);
    } else if (!pasted) {
      // WKWebView can omit macOS NSPasteboard TIFF/image data from clipboardData.
      event.preventDefault();
      const originId = id;
      load(true);
      void Chats.ClipboardImage().then((result) => {
        if (!result.canceled && result.attachment && mountedId.current === originId) {
          appendAttachments(originId, [result.attachment]);
        }
      }, (error) => {
        if (mountedId.current === originId) problem(message(error));
      }).finally(() => {
        if (mountedId.current === originId) load(false);
      });
      return;
    }
    // A long paste is held in the box as the provider's terminal shows it,
    // and sent whole.
    const pastes = (stored.pastes ??= new Map());
    const same = [...pastes.values()].filter((one) => one.length === pasted.length).length + 1;
    const shown = !pasted ? "" : placeholder(provider, pasted.replace(/\r\n?/g, "\n"), pastes.size + 1, same);
    if (!shown || !field.current) return;
    event.preventDefault();
    pastes.set(shown, pasted.replace(/\r\n?/g, "\n"));
    const box = field.current;
    const at = box.selectionStart + shown.length;
    setText(text.slice(0, box.selectionStart) + shown + text.slice(box.selectionEnd));
    requestAnimationFrame(() => box.setSelectionRange(at, at));
  }

  // whole is the draft's text with every long paste put back in full.
  function whole(content: Content): Content {
    let full = content.text;
    for (const [shown, pasted] of stored.pastes ?? []) full = full.split(shown).join(pasted);
    return { ...content, text: full };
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
    void addFiles(extractTransferFiles(event.dataTransfer));
  }

  function key(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return true;
    // Backspace takes a long paste out whole, as in the terminals.
    const box = event.currentTarget;
    if (event.key === "Backspace" && box.selectionStart === box.selectionEnd && stored.pastes?.size) {
      const before = text.slice(0, box.selectionStart);
      const held = [...stored.pastes.keys()].find((shown) => before.endsWith(shown));
      if (held) {
        event.preventDefault();
        const at = box.selectionStart - held.length;
        stored.pastes.delete(held);
        setText(before.slice(0, at) + text.slice(box.selectionStart));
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
        stored.stashPastes = stored.pastes ? new Map(stored.pastes) : undefined;
        stored.pastes = undefined;
        store(empty);
      } else if (stored.stash) {
        if (stored.stashPastes?.size) {
          stored.pastes = new Map(stored.stashPastes);
        }
        store(stored.stash);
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
            <span title={file.name}>{file.name}</span>
            <button type="button" aria-label={"Remove " + file.name} disabled={disabled}
              onClick={() => store({ ...stored.current, attachments: attachments.filter((_, index) => i !== index) })}><Icon name="x" /></button>
          </li>
        );
      })}
    </ul>
  );
  const picker = (
    <span className="attach" ref={attachRef}>
      <input ref={filePicker} type="file" tabIndex={-1} hidden multiple accept={accepts.join(",")} onChange={(event) => {
        const files = Array.from(event.target.files ?? []);
        event.target.value = "";
        void addFiles(files);
      }} />
      <button type="button" className="mini" title="Add attachments" aria-label="Add attachments"
        aria-haspopup={canCapture ? "menu" : undefined} aria-expanded={canCapture ? attachOpen : undefined}
        disabled={disabled || loading}
        onClick={() => {
          if (canCapture) setAttachOpen((open) => !open);
          else filePicker.current?.click();
        }}><Icon name="attach" /></button>
      {canCapture && attachOpen && !disabled && (
        <div className="attachmenu" role="menu" aria-label="Add attachments">
          <button type="button" role="menuitem" onClick={() => { setAttachOpen(false); filePicker.current?.click(); }}>
            <Icon name="file" />Choose files…
          </button>
          <button type="button" role="menuitem" onClick={() => void captureScreenshot()}>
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
  return { current, setText, store, sent, loading, dropping, key, menu, chips, picker, input, blur: () => setToken(undefined), drop, dragProps, whole };
}
