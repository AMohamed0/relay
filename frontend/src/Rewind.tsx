// Going back to an earlier message, as Esc twice or /rewind does in the
// providers' terminals: the person picks one of their own messages, then
// what to take back with it, among the ways the provider offers. The
// message goes back into the box to be changed.
import { useId, useState } from "react";
import type { KeyboardEvent, RefObject } from "react";
import { Chats } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Conversation, Item } from "./conversation";
import { message } from "./state";

// The ways to go back, in the words of Claude Code's rewind menu.
const ways: Record<string, string> = {
  both: "Restore code and conversation",
  conversation: "Restore conversation",
  code: "Restore code",
  summarize_from: "Summarize from here",
  summarize_up_to: "Summarize up to here",
};

type Box = {
  conversation: Conversation;
  view: string;
  field: RefObject<HTMLTextAreaElement | null>;
  offered: string[];
  setText: (text: string) => void;
  problem: (text: string) => void;
  disabled: boolean;
};

export function useRewind({ conversation, view, field, offered, setText, problem, disabled }: Box) {
  const [messages, setMessages] = useState<Item[] | null>(null);
  const [picked, setPicked] = useState<Item>();
  const [active, setActive] = useState(0);
  const id = useId();
  const shown = messages !== null && !disabled;
  const rows = picked ? [...offered.map((way) => ways[way] ?? way), "Never mind"] : (messages ?? []).map((one) => one.text);

  function open() {
    if (!offered.length || disabled) return false;
    const mine = conversation.all().filter((item) => item.kind === "user" && !item.parent && item.id.startsWith("user:") && item.text.trim() !== "");
    if (!mine.length) {
      problem("There is no earlier message to go back to yet.");
      return true;
    }
    setMessages(mine);
    setPicked(undefined);
    setActive(mine.length - 1);
    return true;
  }
  function close() {
    setMessages(null);
    setPicked(undefined);
    field.current?.focus();
  }
  async function back(item: Item, way: string) {
    close();
    problem("");
    try {
      await Chats.Rewind(view, item.id, way);
      // With the conversation taken back, the message is the person's to change and send again.
      if (way !== "code" && !way.startsWith("summarize_")) setText(item.text);
    } catch (error) {
      problem(message(error));
    }
  }
  function choose(index: number) {
    if (!picked) {
      const item = messages?.[index];
      if (!item) return;
      // A provider with one way to go back asks nothing more.
      if (offered.length === 1) void back(item, offered[0]);
      else { setPicked(item); setActive(0); }
    } else if (index >= offered.length) close();
    else void back(picked, offered[index]);
  }
  function key(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (!shown) return false;
    if (event.key === "Escape") { if (picked) { setPicked(undefined); setActive((messages?.length ?? 1) - 1); } else close(); }
    else if (event.key === "ArrowUp" || event.key === "ArrowDown") setActive((active + (event.key === "ArrowDown" ? 1 : -1) + rows.length) % rows.length);
    else if (event.key === "Enter" && !event.shiftKey) choose(active);
    else if (/^[1-9]$/.test(event.key) && picked && Number(event.key) <= rows.length) choose(Number(event.key) - 1);
    else return false;
    event.preventDefault();
    return true;
  }

  const menu = shown && (
    <div className="slash rewind" onMouseDown={(event) => event.preventDefault()}>
      <p className="modetitle">{picked ? "Go back to before “" + picked.text.split("\n", 1)[0].slice(0, 80) + "”" : "Go back to before one of your messages"}</p>
      <ul id={id} role="listbox" aria-label={picked ? "What to restore" : "Your earlier messages"}>
        {rows.map((row, i) => (
          <li key={i + row} role="option" aria-selected={i === active} className={i === active ? "on" : undefined} onMouseMove={() => setActive(i)} onClick={() => choose(i)}>
            <span>{row.split("\n", 1)[0]}</span>
          </li>
        ))}
      </ul>
      <p className="slashhint"><span><i>enter select</i><i>esc {picked ? "back" : "cancel"}</i></span></p>
    </div>
  );
  return { open, menu, key, shown };
}
