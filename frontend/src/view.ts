// The open view of a session's conversation: what Go sends while it is open,
// and the way for an answer to reach the provider.
import { useEffect, useState } from "react";
import { Events } from "@wailsio/runtime";
import { RelayChatEnded, RelayChatUpdated } from "../bindings/events";
import { Chats } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { ChatEvent } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Conversation } from "./conversation";
import { message } from "./state";
import type { Session } from "./state";

// useView keeps a view of a session's conversation open while its caller is on screen, and fills
// the conversation from it. onView hears the view's ID, and an empty one once the view has closed.
export function useView(session: Session, conversation: Conversation, onView: (view: string) => void) {
  // round counts the views that closed under the person, so a new one opens when the program is back.
  const [round, setRound] = useState(0);
  // trouble is why the conversation could not be opened, and refusal what the provider's side turned down.
  const [trouble, setTrouble] = useState("");
  const [refusal, setRefusal] = useState({ text: "", count: 0 });
  useEffect(() => {
    if (!session.live || session.legacy) return;
    let open = "";
    let closed = false;
    let retry = 0;
    // Changes or an immediate close can arrive before Open returns the view's ID.
    let early: ChatEvent[] = [];
    const earlyEnded = new Set<string>();
    const take = (event: ChatEvent) => {
      if (event.updates?.length) conversation.apply(event.updates);
      if (event.problem) {
        conversation.clearPending();
        setRefusal((now) => ({ text: event.problem, count: now.count + 1 }));
      }
    };
    const again = () => {
      if (closed) return;
      const delay = Math.min(1000, 150 * Math.pow(2, Math.min(round, 3)));
      retry = window.setTimeout(() => setRound((n) => n + 1), delay);
    };
    const offUpdate = Events.On(RelayChatUpdated, (event) => {
      if (!open) early.push(event.data);
      else if (event.data.view === open) take(event.data);
    });
    // The provider's program has gone. If the session is still live, it is being started again: look in a moment.
    const offEnd = Events.On(RelayChatEnded, (event) => {
      if (!open) {
        if (typeof event.data === "string") earlyEnded.add(event.data);
        return;
      }
      if (event.data !== open) return;
      open = "";
      onView("");
      again();
    });
    Chats.Open(session.id).then(
      (id) => {
        if (closed) return void Chats.Close(id);
        for (const event of early) if (event.view === id) take(event);
        early = [];
        if (earlyEnded.has(id)) {
          earlyEnded.clear();
          onView("");
          again();
          return;
        }
        earlyEnded.clear();
        open = id;
        setTrouble("");
        onView(id);
      },
      // The core refused, most likely because the program just ended. Ask again with progressive backoff.
      (error) => {
        if (closed) return;
        setTrouble(message(error));
        again();
      },
    );
    return () => {
      closed = true;
      clearTimeout(retry);
      offUpdate();
      offEnd();
      if (open) void Chats.Close(open);
      onView("");
    };
  }, [conversation, session.id, session.live, session.legacy, session.terminal, round, onView]);
  return { trouble, refusal, setRefusal };
}
