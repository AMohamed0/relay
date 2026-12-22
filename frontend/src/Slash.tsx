// Both composers use the same menu. Commands are distinct from messages,
// including when a command has arguments or the send button was clicked.
import { useEffect, useId, useRef, useState } from "react";
import type { KeyboardEvent, RefObject } from "react";
import type { Choice, SlashCommand } from "../bindings/github.com/AMohamed0/relay/internal/chat";
import { actions, message } from "./state";
import type { Dialog } from "./App";
import "./composer.css";

export type Action = {
  name: string;
  description: string;
  argument?: string;
  choices?: Choice[];
  current?: string;
  run: (args: string) => void | Promise<void>;
  provider?: boolean;
};

export function generalCommands(open: (dialog: Dialog) => void): Action[] {
  return [
    { name: "settings", description: "Open Relay settings", run: () => open({ kind: "settings" }) },
    { name: "search", description: "Find a session by name", run: () => open({ kind: "search" }) },
    { name: "resume", description: "Choose a session to return to", run: () => open({ kind: "search" }) },
    { name: "usage", description: "Show provider limits", run: () => actions.show("usage") },
    { name: "theme", description: "Choose a theme or wallpaper", run: () => open({ kind: "settings" }) },
    { name: "workspace", description: "Open or create a workspace", run: () => open({ kind: "workspace" }) },
  ];
}

// Keep both actions reachable when the provider uses a Relay name.
export function combined(local: Action[], remote: SlashCommand[], run: (name: string, args: string) => Promise<void>): Action[] {
  const names = new Set(local.map((c) => c.name));
  const seen = new Set<string>();
  const commands: Action[] = [];
  for (const c of remote) {
    if (!c.name || seen.has(c.name) || /[\s/]/.test(c.name)) continue;
    seen.add(c.name);
    commands.push({ ...c, name: names.has(c.name) ? "provider:" + c.name : c.name, provider: true, run: (args) => run(c.name, args) });
  }
  return [...commands, ...local];
}

type Field = HTMLTextAreaElement | HTMLInputElement;
type Box = {
  field: RefObject<Field | null>;
  provider: string;
  commands: Action[];
  text: string;
  setText: (value: string) => void;
  // whole puts back in full the long pastes the text holds as placeholders.
  whole: (text: string) => string;
  problem: (reason: string) => void;
  disabled: boolean;
};

export function useSlash({ field, provider, commands, text, setText, whole, problem, disabled }: Box) {
  const id = useId();
  const [active, setActive] = useState(0);
  const [dismissed, dismiss] = useState(false);
  const [focused, focus] = useState(false);
  const [openedPicker, setOpenedPicker] = useState<string>();
  const running = useRef(false);
  const match = /^\/([^\s/]*)(?:\s+([\s\S]*))?$/.exec(text);
  const query = match?.[1].toLowerCase();
  const args = match?.[2];
  const change = (value: string) => {
    setOpenedPicker(undefined);
    setText(value);
    setActive(0);
    dismiss(false);
    problem("");
  };
  const all: Action[] = [...commands, { name: "help", description: "Show available commands", run: () => change("/") }];
  const exact = all.find((cmd) => cmd.name.toLowerCase() === query);
  const shortcutPicker = openedPicker ? all.find((cmd) => cmd.name === openedPicker && cmd.choices?.length) : undefined;
  const picker = shortcutPicker ?? (args !== undefined && exact?.choices?.length ? exact : undefined);
  const filter = (shortcutPicker ? "" : args)?.trim().toLowerCase() || "";
  const choices = picker?.choices?.filter((c) => (c.label + " " + c.id).toLowerCase().includes(filter)) ?? [];
  const matches = query === undefined || args !== undefined ? [] : all.filter((cmd) => cmd.name.toLowerCase().startsWith(query));
  if (exact && matches.length && matches[0] !== exact) matches.unshift(...matches.splice(matches.indexOf(exact), 1));
  const rows = picker ? choices.map((c) => ({ title: c.label, hint: c.label === c.id ? "" : c.id, tag: c.id === picker.current ? "Selected" : "" }))
    : matches.map((c) => ({ title: "/" + c.name, hint: c.description || c.argument || "", tag: c.provider ? provider : "Relay" }));
  const index = Math.min(active, Math.max(0, rows.length - 1));
  const shown = focused && !disabled && (!dismissed && !!match && (args === undefined || !!picker) || !!shortcutPicker);
  const expanded = shown && rows.length > 0;
  const selected = id + "-" + index;

  useEffect(() => {
    if (expanded) document.getElementById(selected)?.scrollIntoView({ block: "nearest" });
  }, [expanded, selected, text]);

  function invoke(cmd: Action, arg: string, picked = false) {
    if (disabled || running.current) return;
    field.current?.focus();
    if (!picked && !arg && cmd.choices?.length) return change("/" + cmd.name + " ");
    if (arg && !cmd.provider && !cmd.choices?.length && !cmd.argument) {
      problem("/" + cmd.name + " takes no arguments.");
      return;
    }
    running.current = true;
    if (shortcutPicker) setOpenedPicker(undefined);
    else change("");
    const original = text;
    Promise.resolve().then(() => cmd.run(whole(arg))).catch((error) => {
      if (field.current && !field.current.value) setText(original);
      problem(message(error));
    }).finally(() => { running.current = false; });
  }

  function choose(i: number, complete = false) {
    if (picker) return invoke(picker, choices[i].id, true);
    const cmd = matches[i];
    if (!cmd) return;
    if (complete || (cmd.argument && !cmd.choices?.length && query !== cmd.name.toLowerCase())) {
      change("/" + cmd.name + " ");
      field.current?.focus();
    } else invoke(cmd, "");
  }

  function submit() {
    if (shortcutPicker) {
      if (expanded) choose(index);
      return true;
    }
    if (!match) return false;
    if (disabled) return true;
    if (expanded && !filter) choose(index);
    else if (picker) {
      const value = choices.find((c) => c.id.toLowerCase() === filter || c.label.toLowerCase() === filter);
      if (value) invoke(picker, value.id, true);
      else if (choices.length && expanded) choose(index);
      else problem("Choose a value from /" + picker.name + ".");
    } else if (exact) invoke(exact, args ?? "");
    else if (!query) { change("/"); field.current?.focus(); }
    else problem("/" + match[1] + " is unavailable here. Type / for available commands. No message was sent.");
    return true;
  }

  function key(event: KeyboardEvent<Field>) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return true;
    if (!shown) return false;
    if (event.key === "Escape") {
      setOpenedPicker(undefined);
      dismiss(true);
    }
    else if (expanded && (event.key === "ArrowUp" || event.key === "ArrowDown")) {
      setActive((index + (event.key === "ArrowDown" ? 1 : -1) + rows.length) % rows.length);
    } else if (expanded && event.key === "Tab" && !event.shiftKey) choose(index, !picker);
    else if (expanded && event.key === "Enter" && !event.shiftKey) choose(index);
    else return false;
    event.preventDefault();
    return true;
  }

  const menu = shown && (
    <div className="slash" onMouseDown={(e) => e.preventDefault()}>
      {expanded ? (
        <ul id={id} role="listbox" aria-label={picker ? "/" + picker.name : "Commands"}>
          {rows.map(({ title, hint, tag }, i) => (
            <li key={title + i} role="option" aria-selected={i === index} id={id + "-" + i} className={i === index ? "on" : undefined}
              onClick={() => choose(i)} onMouseMove={() => setActive(i)} title={hint}>
              <b>{title}</b><span>{hint}</span><small>{tag}</small>
            </li>
          ))}
        </ul>
      ) : <p className="noresults" role="status">{picker ? "No matching choice" : "No matching command"}</p>}
      <div className="slashhint">
        {picker ? "/" + picker.name : provider + " and Relay"}
        <span aria-hidden="true">
          <i>↑ ↓ Navigate</i>
          <i>↵ Select</i>
          <i>esc Close</i>
        </span>
      </div>
    </div>
  );
  const input = {
    role: "combobox",
    "aria-autocomplete": "list" as const,
    "aria-expanded": expanded,
    "aria-controls": expanded ? id : undefined,
    "aria-activedescendant": expanded ? selected : undefined,
    onFocus: () => focus(true),
    onBlur: () => { focus(false); setOpenedPicker(undefined); },
    onChange: (e: React.ChangeEvent<Field>) => change(e.target.value),
  };
  function openPicker(name: string) {
    const command = all.find((cmd) => cmd.name === name && cmd.choices?.length);
    if (disabled || !command) return false;
    setActive(Math.max(0, command.choices!.findIndex((choice) => choice.id === command.current)));
    setOpenedPicker(name);
    field.current?.focus();
    return true;
  }
  return { menu, input, key, submit, openPicker, picking: !!shortcutPicker, hint: !shown && args !== undefined && exact?.argument ? exact.argument : "" };
}
