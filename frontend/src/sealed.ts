// How a page an agent wrote is kept apart from Relay.
//
// The page is text in a sandboxed frame with an origin of its own, so it has no way to this window,
// to what Relay calls in Go, or to another page's storage. The policy below comes before anything of
// the page's and cannot be loosened by it: it loads nothing, connects to nothing and opens no frame.
// index.html forbids frames any address at all, so the page cannot go anywhere else either.
//
// The script put in front of the page is a convenience for it and guards nothing. It hands Relay
// what the page would have posted to its server, and the links the person clicks. Relay reads both
// as a stranger's words (Review.tsx).
const policy = [
  "default-src 'none'",
  "script-src 'unsafe-inline'",
  "style-src 'unsafe-inline'",
  "img-src data: blob:",
  "media-src data: blob:",
  "font-src data:",
  "connect-src 'none'",
  "frame-src 'none'",
  "form-action 'none'",
  "base-uri 'none'",
].join("; ");

export function sealed(address: string, html: string): string {
  const from = JSON.stringify(address).replace(/</g, "\\u003c");
  return `<!doctype html><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="${policy}"><meta http-equiv="x-dns-prefetch-control" content="off"><script>(${bridge.toString()})(${from})</script>${html}`;
}

// What the script tells Relay.
export type Told =
  // The page sends something to its server.
  | { relay: "send"; id: number; url: string; type: string; body: string }
  // The person clicked a link.
  | { relay: "link"; url: string }
  // The page asked for something from the network.
  | { relay: "blocked" };

export function told(data: unknown): Told | null {
  if (!data || typeof data !== "object") return null;
  const said = data as Record<string, unknown>;
  if (said.relay === "blocked") return { relay: "blocked" };
  if (said.relay === "link" && typeof said.url === "string" && said.url.length <= 8192) return { relay: "link", url: said.url };
  if (said.relay === "send" && typeof said.id === "number" && typeof said.url === "string" && said.url.length <= 8192 && typeof said.type === "string" && said.type.length <= 512 && typeof said.body === "string") {
    return { relay: "send", id: said.id, url: said.url, type: said.type, body: said.body };
  }
  return null;
}

// What Relay answers a page that sent something: the server's reply, or why it was not sent.
export type Answered = { status: number; type: string; body: string } | { problem: string };

// bridge runs inside the page, alone: it can use nothing from this file.
function bridge(address: string) {
  const parent = window.parent;
  const waiting = new Map<number, { done: (reply: Response) => void; fail: (why: Error) => void }>();
  let count = 0;
  const served = address.startsWith("http:");
  // A page in a frame of its own has no address, so the ones it writes are read from where it was.
  const own = (url: string) => {
    const here = new URL("/", document.baseURI).href;
    const path = url.startsWith(here) ? url.slice(here.length - 1) : url.replace(/^null(?=\/)/, "");
    return served ? new URL(path, address).href : path;
  };
  const post = async (url: string, content: RequestInit) => {
    const made = new Request("data:,", { method: "POST", headers: content.headers, body: content.body });
    const type = made.headers.get("content-type") ?? "";
    const body = await made.text();
    return new Promise<Response>((done, fail) => {
      const id = ++count;
      waiting.set(id, { done, fail });
      parent.postMessage({ relay: "send", id, url: own(url), type, body }, "*");
    });
  };
  window.addEventListener("message", (event) => {
    if (event.source !== parent) return;
    const one = waiting.get(event.data.id);
    if (!one) return;
    waiting.delete(event.data.id);
    const { problem, status, type, body } = event.data;
    if (problem) one.fail(new TypeError(problem));
    else one.done(new Response(body || null, { status, headers: type ? { "content-type": type } : {} }));
  });

  window.fetch = async (input, init) => {
    const whole = input instanceof Request ? input : undefined;
    const method = (init?.method ?? whole?.method ?? "GET").toUpperCase();
    if (method !== "POST") {
      parent.postMessage({ relay: "blocked" }, "*");
      throw new TypeError("This page cannot load anything.");
    }
    return post(whole ? whole.url : String(input), { headers: init?.headers ?? whole?.headers, body: init?.body ?? (whole ? await whole.clone().text() : undefined) });
  };
  const send = (form: HTMLFormElement, button?: HTMLElement | null) => {
    const method = button?.getAttribute("formmethod") ?? form.getAttribute("method") ?? "get";
    if (method.toLowerCase() !== "post") return;
    const fields = new FormData(form, button);
    const plain = form.enctype !== "multipart/form-data";
    const body = plain ? new URLSearchParams([...fields].map(([name, value]) => [name, typeof value === "string" ? value : value.name])) : fields;
    post(button?.getAttribute("formaction") ?? form.getAttribute("action") ?? address, { body }).catch(() => undefined);
  };
  HTMLFormElement.prototype.submit = function () {
    send(this);
  };
  // These hear what the page's own listeners left alone.
  window.addEventListener("submit", (event) => {
    if (event.defaultPrevented) return;
    event.preventDefault();
    send(event.target as HTMLFormElement, event.submitter);
  });
  const go = (url: string) => {
    try {
      parent.postMessage({ relay: "link", url: new URL(url, served ? address : "file://" + address.split("/").map(encodeURIComponent).join("/")).href }, "*");
    } catch {
      // It names no address.
    }
  };
  window.addEventListener("click", (event) => {
    const link = event.target instanceof Element ? event.target.closest("a[href]") : null;
    if (event.defaultPrevented || !link) return;
    event.preventDefault();
    const url = link.getAttribute("href") ?? "";
    if (!url.startsWith("#")) go(url);
    else if (url.length < 2) window.scrollTo(0, 0);
    else document.getElementById(url.slice(1))?.scrollIntoView();
  });
  window.open = (url) => {
    if (url) go(String(url));
    return null;
  };

  // A page with no origin may keep nothing, and one that tries stops there. This keeps it until the page closes.
  for (const name of ["localStorage", "sessionStorage"]) {
    const kept = new Map<string, string>();
    Object.defineProperty(window, name, {
      configurable: true,
      value: {
        getItem: (key: string) => kept.get(String(key)) ?? null,
        setItem: (key: string, value: string) => void kept.set(String(key), String(value)),
        removeItem: (key: string) => void kept.delete(String(key)),
        clear: () => kept.clear(),
        key: (at: number) => [...kept.keys()][at] ?? null,
        get length() {
          return kept.size;
        },
      },
    });
  }
  window.addEventListener("securitypolicyviolation", (event) => {
    if (/^(https?|wss?):/.test(event.blockedURI) && !/^https:\/\/fonts\./.test(event.blockedURI)) parent.postMessage({ relay: "blocked" }, "*");
  });
}
