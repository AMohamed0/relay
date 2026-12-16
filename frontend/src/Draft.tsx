import { useEffect, useId, useRef, useState } from "react";
import type { ClipboardEvent, DragEvent, KeyboardEvent, RefObject } from "react";
import { Providers } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Attachment, Draft } from "../bindings/github.com/AMohamed0/relay/internal/chat";
import { Icon } from "./icons";
import { message } from "./state";

type Content = Pick<Draft, "text" | "attachments">;
const empty: Content = { text: "", attachments: [] };
const drafts = new Map<string, { current: Content; history: Content[]; stash?: Content }>();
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
  "application/pdf": "file", "text/plain": "file",
  "audio/wav": "audio", "audio/x-wav": "audio", "audio/mpeg": "audio", "audio/mp4": "audio", "audio/ogg": "audio", "audio/webm": "audio",
};

function encoded(file: File) {
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result).split(",", 2)[1]);
    reader.onerror = () => reject(new Error("Could not read " + file.name + "."));
    reader.readAsDataURL(file);
  });
}

export function useDraft({ id, field, workspace, session = "", provider, disabled, problem, skills = noSkills }: {
  id: string;
  field: RefObject<HTMLTextAreaElement | null>;
  workspace: string;
  session?: string;
  provider: string;
  disabled: boolean;
  problem: (value: string) => void;
  skills?: string[];
}) {
  const [stored] = useState(() => saved(id));
  const [current, update] = useState(stored.current);
  const [loading, load] = useState(false);
  const [token, setToken] = useState<{ at: number; end: number; kind: string; query: string }>();
  const [matches, setMatches] = useState<string[]>([]);
  const [active, setActive] = useState(0);
  const [historyAt, setHistoryAt] = useState(-1);
  const historyDraft = useRef<Content>(empty);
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
    setMatches([]);
    if (!token || disabled) return;
    if (token.kind === "$") {
      setMatches(skills.filter((name) => name.toLowerCase().includes(token.query.toLowerCase())).slice(0, 18));
      return;
    }
    let closed = false;
    const timer = window.setTimeout(() => {
      Providers.ComposerFiles(workspace, session, token.query).then((list) => {
        if (!closed) setMatches(list ?? []);
      }, () => {
        if (!closed) setMatches([]);
      });
    }, 100);
    return () => { closed = true; window.clearTimeout(timer); };
  }, [workspace, session, token, disabled, skills]);

  const selected = menuId + "-" + active;
  useEffect(() => {
    document.getElementById(selected)?.scrollIntoView({ block: "nearest" });
  }, [selected]);

  function addReference(name: string) {
    if (!token || attachments.length >= 12) {
      problem("A message can include up to 12 attachments.");
      return;
    }
    const kind = token.kind === "$" ? "skill" : "mention";
    const item = { kind, name, ...(kind === "mention" ? { path: name } : {}) };
    const next = text.slice(0, token.at) + text.slice(token.end);
    const exists = attachments.some((a) => a.kind === item.kind && a.name === item.name);
    store({ text: next, attachments: exists ? attachments : [...attachments, item] });
    const position = token.at;
    setToken(undefined);
    field.current?.focus();
    requestAnimationFrame(() => field.current?.setSelectionRange(position, position));
  }

  const accepts = Object.entries(types).filter(([mime]) =>
    provider === "codex" ? mime !== "application/pdf" : provider === "claude" ? !mime.startsWith("audio/") : true,
  ).map(([mime]) => mime);

  async function addFiles(files: File[]) {
    if (!files.length || disabled || loading) return;
    const unsupported = files.find((file) => !accepts.includes(file.type));
    if (unsupported) {
      problem(unsupported.name + " is not supported by this provider.");
      return;
    }
    if (attachments.length + files.length > 12 || attachments.reduce((n, a) => n + (a.data?.length ?? 0) * 0.75, 0) + files.reduce((n, f) => n + f.size, 0) > maxMedia + 2) {
      problem("Use up to 12 attachments and 6 MB per message.");
      return;
    }
    load(true);
    try {
      const additions = await Promise.all(files.map(async (file): Promise<Attachment> => ({
        name: file.name, kind: types[file.type], mediaType: file.type, data: await encoded(file),
      })));
      store({ ...stored.current, attachments: [...stored.current.attachments, ...additions] });
      problem("");
    } catch (error) {
      problem(message(error));
    } finally {
      load(false);
      field.current?.focus();
    }
  }

  function paste(event: ClipboardEvent) {
    const files = Array.from(event.clipboardData.files);
    if (files.length && !disabled && !event.clipboardData.getData("text/plain")) {
      event.preventDefault();
      void addFiles(files);
    }
  }

  function drop(event: DragEvent) {
    if (!Array.from(event.dataTransfer.types).includes("Files")) return;
    event.preventDefault();
    void addFiles(Array.from(event.dataTransfer.files));
  }

  function key(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return true;
    if (token && event.key === "Escape") {
      setToken(undefined);
    } else if (matches.length && (event.key === "ArrowDown" || event.key === "ArrowUp")) {
      const step = event.key === "ArrowDown" ? 1 : -1;
      setActive((active + step + matches.length) % matches.length);
    } else if (matches.length && (event.key === "Tab" || event.key === "Enter") && !event.shiftKey) {
      addReference(matches[active] ?? matches[0]);
    } else if (provider === "claude" && event.ctrlKey && event.key === "s") {
      if (text || attachments.length) {
        stored.stash = current;
        store(empty);
      } else if (stored.stash) {
        store(stored.stash);
        stored.stash = undefined;
      }
    } else if ((event.key === "ArrowUp" || event.key === "ArrowDown") && !event.shiftKey && !event.altKey && !event.ctrlKey && !event.metaKey &&
      (historyAt >= 0 || (event.key === "ArrowUp" && event.currentTarget.selectionStart === 0 && event.currentTarget.selectionEnd === 0)) && stored.history.length) {
      if (historyAt === -1) historyDraft.current = current;
      const next = Math.max(-1, Math.min(stored.history.length - 1, historyAt + (event.key === "ArrowUp" ? 1 : -1)));
      setHistoryAt(next);
      store(next === -1 ? historyDraft.current : stored.history[next]);
    } else {
      return false;
    }
    event.preventDefault();
    return true;
  }

  function sent(content: Content, clear = true) {
    stored.history = [content, ...stored.history].slice(0, maxHistory);
    // Keep the latest pasted media and all text drafts, without retaining
    // a separate large binary buffer for each history entry.
    stored.history = stored.history.map((draft, i) => i === 0 ? draft : { ...draft, attachments: draft.attachments.filter((a) => !a.data) });
    if (clear && stored.current === content) store(empty);
    setHistoryAt(-1);
    setToken(undefined);
  }

  const menu = token && !disabled && !!matches.length && (
    <div className="slash references" onMouseDown={(event) => event.preventDefault()}>
      <ul id={menuId} aria-label={token.kind === "$" ? "Skills" : "Workspace files"} role="listbox">
        {matches.map((name, i) => (
          <li key={name} id={menuId + "-" + i} role="option" aria-selected={i === active} className={i === active ? "on" : undefined}
            onMouseMove={() => setActive(i)} onClick={() => addReference(name)}>
            <Icon name="file" /><span>{name}</span>
          </li>
        ))}
      </ul>
    </div>
  );
  const chips = !!attachments.length && (
    <ul className="draftfiles" aria-label="Attachments">
      {attachments.map((file, i) => (
        <li key={file.name + i}>
          <Icon name="file" /><span title={file.name}>{file.name}</span>
          <button type="button" aria-label={"Remove " + file.name} disabled={disabled}
            onClick={() => store({ ...stored.current, attachments: attachments.filter((_, index) => i !== index) })}><Icon name="x" /></button>
        </li>
      ))}
    </ul>
  );
  const picker = (
    <span className="attach">
      <input ref={filePicker} type="file" tabIndex={-1} hidden multiple accept={accepts.join(",")} onChange={(event) => {
        const files = Array.from(event.target.files ?? []);
        event.target.value = "";
        void addFiles(files);
      }} />
      <button type="button" className="mini" title="Add attachments" aria-label="Add attachments" disabled={disabled || loading}
        onClick={() => filePicker.current?.click()}><Icon name="attach" /></button>
    </span>
  );
  const input = {
    onPaste: paste,
    onClick: () => { if (field.current) updateToken(text, field.current.selectionStart); },
    blur: () => setToken(undefined),
    ...(menu ? { "aria-expanded": true, "aria-controls": menuId, "aria-activedescendant": selected } : {}),
  };
  return { current, setText, store, sent, loading, key, menu, chips, picker, input, drop };
}
