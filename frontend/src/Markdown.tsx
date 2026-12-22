// A provider's text, drawn from its Markdown. Nothing in it can run or load:
// raw HTML stays text, pictures are named and not fetched, and a link opens
// in the person's browser and never in this window, except for a page the
// session made, which opens sealed off beside the conversation (Review.tsx).
import { memo, useContext, useEffect, useRef, useState } from "react";
import type { ComponentProps, KeyboardEvent as ReactKeyboardEvent } from "react";
import ReactMarkdown, { defaultUrlTransform } from "react-markdown";
import type { Components } from "react-markdown";
import remarkGfm from "remark-gfm";
import { Browser } from "@wailsio/runtime";
import { Icon } from "./icons";
import { Opener } from "./Review";
import { isPage, message } from "./state";

const web = (address: string | undefined): address is string => /^https?:\/\//i.test(address ?? "");

// plain is a link's address as it was written: Markdown percent-encodes a path's spaces and accents.
function plain(address: string): string {
  if (web(address) || /^file:/i.test(address)) return address;
  try {
    return decodeURIComponent(address);
  } catch {
    return address;
  }
}

// Link opens a web address in the person's browser, or a page of the session's. It has no href, so no click,
// key, drag or menu can make the window itself go there.
function Link({ href, title, children }: ComponentProps<"a">) {
  const [failed, setFailed] = useState("");
  const opener = useContext(Opener);
  const page = opener && href && isPage(href);
  if (!href || (!web(href) && !page)) return <>{children}</>;
  const open = () =>
    void (page ? opener(plain(href)) : Browser.OpenURL(href)).then(
      () => setFailed(""),
      (error) => setFailed(page ? message(error) : "could not open"),
    );
  function onKeyDown(event: ReactKeyboardEvent) {
    if (event.key !== "Enter") return;
    event.preventDefault();
    open();
  }
  return (
    <>
      <a role="link" tabIndex={0} title={title || href} onClick={open} onKeyDown={onKeyDown}>
        {children}
      </a>
      {failed && (
        <span className="unopened" role="alert">
          {" "}
          ({failed})
        </span>
      )}
    </>
  );
}

// A picture is shown as a link to it. Fetching it would tell its server that the person read this.
function Picture({ src, alt }: ComponentProps<"img">) {
  const address = typeof src === "string" ? src : undefined;
  return <Link href={address}>{alt || address || "Picture"}</Link>;
}

// A wide table or a long line of code scrolls sideways inside its own box, which the keyboard can reach.
function Table({ children }: ComponentProps<"table">) {
  return (
    <div className="wide" role="group" aria-label="Table" tabIndex={0}>
      <table>{children}</table>
    </div>
  );
}

// A block of code has a button that copies all of it, the part scrolled out of sight too.
function Pre({ children }: ComponentProps<"pre">) {
  const code = useRef<HTMLPreElement>(null);
  const [copied, setCopied] = useState<"" | "done" | "failed">("");
  useEffect(() => {
    if (!copied) return;
    const wait = window.setTimeout(() => setCopied(""), 1600);
    return () => window.clearTimeout(wait);
  }, [copied]);
  async function copy() {
    try {
      await navigator.clipboard.writeText((code.current?.textContent ?? "").replace(/\n$/, ""));
      setCopied("done");
    } catch {
      setCopied("failed");
    }
  }
  const label = copied === "done" ? "Copied" : copied === "failed" ? "Could not copy" : "Copy code";
  return (
    <div className="codebox">
      <pre ref={code} role="group" aria-label="Code" tabIndex={0}>
        {children}
      </pre>
      <button type="button" className={"mini copy " + copied} aria-label={label} title={label} onClick={() => void copy()}>
        <Icon name={copied === "done" ? "check" : copied === "failed" ? "x" : "copy"} />
      </button>
    </div>
  );
}

// Code that is the address of a page, which is how agents often name one, opens it too.
function Code({ className, children }: ComponentProps<"code">) {
  const opener = useContext(Opener);
  const code = <code className={className}>{children}</code>;
  if (!opener || typeof children !== "string" || !/^(https?:\/\/|file:\/\/|~?\/)\S/i.test(children) || children.includes("\n") || !isPage(children)) return code;
  return <Link href={/^[~/]/.test(children) ? encodeURI(children) : children}>{code}</Link>;
}

// A page's file:// address is kept, which is dropped otherwise. Only Go opens it.
const keep = (address: string) => (/^file:\/\//i.test(address) ? address : defaultUrlTransform(address));

const components: Components = { a: Link, code: Code, img: Picture, table: Table, pre: Pre };
const plugins = [remarkGfm];

const Block = memo(function Block({ text }: { text: string }) {
  return (
    <ReactMarkdown remarkPlugins={plugins} components={components} urlTransform={keep}>
      {text}
    </ReactMarkdown>
  );
});

const fenceStart = /^\s*(`{3,}|~{3,})/;
const listStart = /^([-*+]|\d{1,9}[.)])\s/;
// A link written as [name][ref] finds its address anywhere in the text, so such a text is never cut.
const reference = /^ {0,3}\[[^\]]+\]:/m;

// blocks cuts Markdown where one top-level block ends and the next begins, so a long reply that is
// still being written parses only its last block again. A cut is made at an empty line that is
// outside a code fence and is followed by a line that starts at the margin. A list whose items are
// set apart by empty lines stays in one piece, so it keeps its numbering and its spacing.
export function blocks(text: string): string[] {
  if (reference.test(text)) return [text];
  const out: string[] = [];
  let start = 0;
  let at = 0;
  let fence = "";
  let empty = false;
  let list = false;
  let first = true;
  while (at < text.length) {
    let end = text.indexOf("\n", at);
    if (end < 0) end = text.length;
    const line = text.slice(at, end);
    const mark = fenceStart.exec(line)?.[1];
    if (fence) {
      if (mark && mark[0] === fence[0] && mark.length >= fence.length && line.trim() === mark) fence = "";
    } else {
      const margin = line !== "" && line[0] !== " " && line[0] !== "\t";
      if (first && margin) {
        list = listStart.test(line);
        first = false;
      } else if (empty && margin && !(list && listStart.test(line))) {
        out.push(text.slice(start, at));
        start = at;
        list = listStart.test(line);
      }
      if (mark) fence = mark;
    }
    empty = !fence && line.trim() === "";
    at = end + 1;
  }
  out.push(text.slice(start));
  return out;
}

// A code fence arrives one tick at a time. Until its third tick is here, the line is held back,
// so the text does not flash as something else first.
const halfFence = /(^|\n)[ \t]*(`{1,2}|~{1,2})$/;

export const Markdown = memo(function Markdown({ text, writing = false }: { text: string; writing?: boolean }) {
  const steady = writing ? text.replace(halfFence, "$1") : text;
  return (
    <div className="md">
      {blocks(steady).map((block, i) => (
        <Block key={i} text={block} />
      ))}
    </div>
  );
});
