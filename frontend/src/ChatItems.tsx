// How each kind of item in a conversation is drawn: the person's message, the
// provider's text, its thinking, a step it took, and a notice.
import { memo, useContext, useMemo, useState } from "react";
import type { ReactNode } from "react";
import { Chats } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { message } from "./state";
import { Icon } from "./icons";
import { Markdown } from "./Markdown";
import { AskCard } from "./ChatAsk";
import { Lines } from "./Panel";
import { Finding, Viewing, useItem, useUnder } from "./conversation";
import type { Conversation, Item, Tool } from "./conversation";
import type { Action as CardAction } from "../bindings/github.com/AMohamed0/relay/internal/chat/models";

// Explicit management commands that card buttons may invoke on user click.
const CARD_COMMANDS = new Set([
  "tasks", "ps", "stop", "mcp", "plugin", "plugins", "login", "logout",
  "agents", "subagents", "hooks", "permissions", "memories",
  "approve", "artifact", "statusline", "title", "goal",
  "archive", "delete", "remote-control", "sandbox", "add-dir", "cd",
]);

const holds = (query: string, text: string) => query !== "" && text.toLowerCase().includes(query);

// A long diff or output shows this many lines until the person asks for the rest.
// Two lines more than that are shown as they are: a button would take the same room.
const SHORT = 14;

// span says how long something took, in the units a person would use.
export function span(ms: number): string {
  const seconds = Math.max(1, Math.round(ms / 1000));
  if (seconds < 60) return seconds + "s";
  if (seconds < 3600) return Math.floor(seconds / 60) + "m " + String(seconds % 60).padStart(2, "0") + "s";
  return Math.floor(seconds / 3600) + "h " + String(Math.floor((seconds % 3600) / 60)).padStart(2, "0") + "m";
}

function Row({ item, look, children }: { item: Item; look: string; children: ReactNode }) {
  return (
    <div className={"item " + look} data-id={item.id}>
      {children}
    </div>
  );
}

const Chevron = () => <Icon name="right" className="icon chev" />;

function Thinking({ item }: { item: Item }) {
  const [open, setOpen] = useState(false);
  const query = useContext(Finding);
  const has = item.text.trim() !== "";
  const shown = has && (open || holds(query, item.text));
  const label = !item.done ? "Thinking…" : item.tookMs ? "Thought for " + span(item.tookMs) : "Thought";
  return (
    <Row item={item} look="thinking">
      {has ? (
        <button type="button" className="fold" aria-expanded={shown} onClick={() => setOpen(!shown)}>
          {label}
          <Chevron />
        </button>
      ) : (
        <span className="fold">{label}</span>
      )}
      {shown && (
        <div className="aside">
          <Markdown text={item.text} writing={!item.done} />
        </div>
      )}
    </Row>
  );
}

// A step that is still running reads in the present tense.
const running: Record<string, string> = { Ran: "Running", Edited: "Editing", Wrote: "Writing", Read: "Reading", Searched: "Searching", Fetched: "Fetching", Used: "Using" };

function Outcome({ tool }: { tool: Tool }) {
  if (tool.status === "running") {
    return (
      <span className="stat mark running" role="img" aria-label="Running">
        <i className="state running" aria-hidden="true" />
      </span>
    );
  }
  if (tool.status === "failed") return <span className="stat red">failed</span>;
  if (tool.status === "denied") return <span className="stat amber">denied</span>;
  if (tool.added || tool.removed) {
    return (
      <span className="stat">
        <span className="green">+{tool.added}</span> <span className="red">−{tool.removed}</span>
      </span>
    );
  }
  return null;
}

// Diff draws a change line by line. A line that is only "⋯" stands for the lines left out between two places.
export const Diff = memo(function Diff({ text }: { text: string }) {
  return (
    <div className="code change">
      {text.split("\n").map((line, i) => {
        const sign = line[0];
        const rest = line.slice(1);
        if (sign !== "+" && sign !== "-" && rest.trim() === "⋯") {
          return (
            <div className="skip" key={i} aria-label="Lines left out">
              ⋯
            </div>
          );
        }
        return (
          <div className={sign === "+" ? "plus" : sign === "-" ? "minus" : undefined} key={i}>
            <i>{sign === "+" ? "+" : sign === "-" ? "−" : " "}</i>
            <span>{rest || " "}</span>
          </div>
        );
      })}
    </div>
  );
});

// The colour codes a command prints for a terminal mean nothing here.
const colourCodes = /\u001b\[[0-9;?]*[ -/]*[@-~]/g;

// cut says where the first lines of a text end, where its last lines begin, and how many lines it has.
function cut(text: string, lines: number): { head: number; tail: number; total: number } {
  const breaks: number[] = [];
  for (let at = text.indexOf("\n"); at >= 0; at = text.indexOf("\n", at + 1)) breaks.push(at);
  const total = breaks.length + 1;
  if (total <= lines) return { head: text.length, tail: 0, total };
  return { head: breaks[lines - 1], tail: breaks[total - lines - 1] + 1, total };
}

// Body is a step's diff or output. A long one is cut, and a button shows the rest, so the conversation
// never has a second scroll bar inside it. A diff is cut to its first lines. Output is cut to its last:
// what a command printed at the end, its verdict or its error, is what the person looks for.
function Body({ tool, query }: { tool: Tool; query: string }) {
  const [all, setAll] = useState(false);
  const { text, total, long, hidden, preview } = useMemo(() => {
    const cleaned = tool.diff || tool.output.replace(colourCodes, "");
    const sliced = cut(cleaned, SHORT);
    const isLong = sliced.total > SHORT + 2;
    return {
      text: cleaned,
      total: sliced.total,
      long: isLong,
      hidden: isLong ? (tool.diff ? cleaned.slice(sliced.head) : cleaned.slice(0, sliced.tail)) : "",
      preview: isLong ? (tool.diff ? cleaned.slice(0, sliced.head) : "\u22ef\n" + cleaned.slice(sliced.tail)) : cleaned,
    };
  }, [tool.diff, tool.output]);
  const whole = all || !long || holds(query, hidden);
  const shown = whole ? text : preview;
  return (
    <>
      {tool.diff ? <Diff text={shown} /> : <pre className="code out">{shown}</pre>}
      {long && (
        <button type="button" className="more" aria-expanded={whole} onClick={() => setAll(!whole)}>
          {whole ? "Show less" : `Show all ${total} lines`}
        </button>
      )}
    </>
  );
}

function Step({ conversation, item, tool }: { conversation: Conversation; item: Item; tool: Tool }) {
  const [open, setOpen] = useState(true);
  const query = useContext(Finding);
  const helpers = useUnder(conversation, item.id);
  // A command too long for the row's one line is given whole inside the row.
  const command = tool.title.trim();
  const long = command.includes("\n") || command.length > 96;
  const body = tool.diff !== "" || tool.output !== "";
  const images = (tool.images ?? []).filter((src) => src.startsWith("data:image/"));
  const listed = (item.tasks?.length ?? 0) > 0;
  const folds = body || long || listed || images.length > 0 || !!tool.progress || helpers.length > 0;
  const matchInStep =
    query !== "" &&
    (holds(query, tool.progress ?? "") ||
      holds(query, command) ||
      holds(query, tool.diff) ||
      holds(query, tool.output.replace(colourCodes, "")) ||
      (item.tasks?.some((t) => holds(query, t.text)) ?? false) ||
      helpers.some((id) => {
        const sub = conversation.item(id);
        return !!sub && (holds(query, sub.text) || holds(query, sub.tool?.title ?? "") || holds(query, sub.tool?.output ?? "") || holds(query, sub.tool?.diff ?? ""));
      }));
  const shown = open || matchInStep;
  const verb = tool.status === "running" ? (running[tool.verb] ?? tool.verb) : tool.verb;
  const meta: string[] = [];
  if (tool.agentType) meta.push(tool.agentType);
  if (tool.toolsUsed) meta.push(`${tool.toolsUsed} ${tool.toolsUsed === 1 ? "tool" : "tools"}`);
  if (tool.tokens) meta.push(`${tool.tokens >= 1000 ? (tool.tokens / 1000).toFixed(1) + "k" : tool.tokens} tok`);
  const heading = (
    <>
      <span className="verb">{verb}</span>
      <code className="title">{command.split("\n", 1)[0]}</code>
      {meta.length > 0 && <span className="agentmeta">{meta.join(" · ")}</span>}
      <Outcome tool={tool} />
      {folds && <Chevron />}
    </>
  );
  return (
    <Row item={item} look={"tool" + (tool.status ? " " + tool.status : "")}>
      {folds ? (
        <button type="button" className="head" aria-expanded={shown} title={command} onClick={() => setOpen(!shown)}>
          {heading}
        </button>
      ) : (
        <div className="head" title={command}>
          {heading}
        </div>
      )}
      {shown && tool.progress && <p className="agentprogress">{tool.progress}</p>}
      {shown && long && <pre className="code command">{command}</pre>}
      {shown && listed && (
        <ul className="tasks">
          {item.tasks!.map((task, i) => (
            <li key={i + task.text} className={task.state}>
              <span aria-hidden="true">{task.state === "done" ? "✔" : "□"}</span>
              <span className="visually">{task.state === "done" ? "Done:" : task.state === "active" ? "In progress:" : "To do:"}</span>
              <span className="what">{task.text}</span>
            </li>
          ))}
        </ul>
      )}
      {shown && body && <Body tool={tool} query={query} />}
      {shown && images.length > 0 && (
        <div className="toolimages">
          {images.map((src, i) => (
            <img key={i} src={src} alt={"Screenshot " + (i + 1)} loading="lazy" />
          ))}
        </div>
      )}
      {shown && helpers.length > 0 && (
        <div className="under" role="group" aria-label={"What the helper did for " + command.split("\n", 1)[0]}>
          {helpers.map((id) => (
            <Entry key={id} conversation={conversation} id={id} />
          ))}
        </div>
      )}
    </Row>
  );
}


// CardActions renders explicit user-triggered buttons inside a provider card.
function CardActions({ actions }: { actions: CardAction[] }) {
  const { view } = useContext(Viewing);
  const [sending, setSending] = useState(false);
  const [problem, setProblem] = useState("");
  const allowed = actions.filter((a) => CARD_COMMANDS.has(a.command));
  if (!allowed.length) return null;
  async function run(action: CardAction) {
    if (!CARD_COMMANDS.has(action.command)) return;
    setSending(true);
    setProblem("");
    try {
      await Chats.Slash(view, action.command, action.args ?? "");
    } catch (error) {
      setProblem(message(error));
    } finally {
      setSending(false);
    }
  }
  return (
    <span className="task-actions">
      {allowed.map((action, i) => (
        <button type="button" key={i + action.label + (action.args ?? "")} className={action.warn ? "line danger" : "line"} disabled={!view || sending} onClick={() => void run(action)}>
          {action.label}
        </button>
      ))}
      {problem && <small className="problem" role="alert">{problem}</small>}
    </span>
  );
}

export const Entry = memo(function Entry({ conversation, id }: { conversation: Conversation; id: string }) {
  const item = useItem(conversation, id);
  if (!item) return null;
  if (item.kind === "tool" && item.tool) return <Step conversation={conversation} item={item} tool={item.tool} />;
  if (item.kind === "ask" && item.ask) {
    return (
      <Row item={item} look={"ask " + (item.ask.answer ? "answered" : "open")}>
        <AskCard item={item} ask={item.ask} />
      </Row>
    );
  }
  if (item.kind === "card" && item.card) {
    // What one of the provider's commands reports, laid out as its terminal's panel.
    const card = item.card;
    return (
      <Row item={item} look="card">
        <section className="callout report" aria-label={card.title}>
          <h4>{card.title}</h4>
          {card.lead && <p className="lead">{card.lead}</p>}
          {card.body && <div className="cardbody"><Markdown text={card.body} /></div>}
          {!!card.lines?.length && <Lines lines={card.lines} />}
          {!!card.actions?.length && <CardActions actions={card.actions} />}
          {card.sections.map((section, i) => (
            <dl key={i + (section.title ?? "")}>
              {section.title && <dt className="group">{section.title}</dt>}
              {section.rows.map((row, j) => {
                const rowActions: CardAction[] = [...(row.actions ?? [])];
                if (row.taskId && rowActions.length === 0) {
                  if (row.taskOutput) rowActions.push({ label: "View output", command: "tasks", args: "output " + row.taskId, warn: false });
                  rowActions.push({ label: "Stop task", command: "tasks", args: "stop " + row.taskId, warn: false });
                }
                return (
                  <div key={j + row.label} className={row.warn ? "warn" : undefined}>
                    <dt>{row.label}</dt>
                    <dd>
                      {row.value}
                      {row.note && <small>{row.note}</small>}
                      {rowActions.length > 0 && <CardActions actions={rowActions} />}
                    </dd>
                  </div>
                );
              })}
            </dl>
          ))}
        </section>
      </Row>
    );
  }
  if (item.kind === "thinking") return <Thinking item={item} />;
  // Text that has not begun takes no room yet.
  if (item.text.trim() === "") return null;
  if (item.kind === "user") {
    return (
      <Row item={item} look="user">
        <div className="bubble">{item.text}</div>
      </Row>
    );
  }
  if (item.kind === "text") {
    return (
      <Row item={item} look="text">
        <Markdown text={item.text} writing={!item.done} />
      </Row>
    );
  }
  return (
    <Row item={item} look={"notice" + (item.warn ? " warn" : "")}>
      {item.text}
    </Row>
  );
});
