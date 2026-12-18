import { useEffect, useId, useRef, useState } from "react";
import type { ClipboardEvent, DragEvent, KeyboardEvent, RefObject } from "react";
import { Providers } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Attachment, Draft } from "../bindings/github.com/AMohamed0/relay/internal/chat";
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

function encoded(file: File) {
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result).split(",", 2)[1]);
    reader.onerror = () => reject(new Error("Could not read " + file.name + "."));
    reader.readAsDataURL(file);
  });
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

export function useDraft({ id, field, workspace, session = "", provider, disabled, problem, skills = noSkills, agents = noSkills }: {
  id: string;
  field: RefObject<HTMLTextAreaElement | null>;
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
  const [token, setToken] = useState<{ at: number; end: number; kind: string; query: string }>();
  const [files, setFiles] = useState<string[]>([]);
  const [active, setActive] = useState(0);
  const [historyAt, setHistoryAt] = useState(-1);
  const historyDraft = useRef<Content>(empty);
  // What was typed into the provider before, in its own terminal or here,
  // read from the provider's own history. This session's own messages come
  // first, with what was attached to them.
  const [recalled, setRecalled] = useState<string[]>([]);
  const [search, setSearch] = useState<{ query: string; at: number }>();
  const seeker = useRef<HTMLInputElement>(null);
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

  const accepts = Object.entries(types).filter(([mime]) =>
    provider === "codex" ? mime !== "application/pdf" && !mime.startsWith("video/")
    : provider === "claude" ? !mime.startsWith("audio/") && !mime.startsWith("video/") && !["image/bmp", "image/tiff", "image/svg+xml"].includes(mime)
    : true,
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
    const pasted = event.clipboardData.getData("text/plain");
    if (files.length && !disabled && !pasted) {
      event.preventDefault();
      void addFiles(files);
      return;
    }
    // A long paste is held in the box as the provider's terminal shows it,
    // and sent whole.
    const pastes = (stored.pastes ??= new Map());
    const same = [...pastes.values()].filter((one) => one.length === pasted.length).length + 1;
    const shown = disabled || !pasted ? "" : placeholder(provider, pasted.replace(/\r\n?/g, "\n"), pastes.size + 1, same);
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

  function drop(event: DragEvent) {
    if (!Array.from(event.dataTransfer.types).includes("Files")) return;
    event.preventDefault();
    void addFiles(Array.from(event.dataTransfer.files));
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
  const refMenu = token && !disabled && !!matches.length;
  const input = {
    onPaste: paste,
    onClick: () => { if (field.current) updateToken(text, field.current.selectionStart); },
    ...(refMenu && !seeking ? { "aria-expanded": true, "aria-controls": menuId, "aria-activedescendant": selected } : {}),
  };
  return { current, setText, store, sent, loading, key, menu, chips, picker, input, blur: () => setToken(undefined), drop, whole };
}
