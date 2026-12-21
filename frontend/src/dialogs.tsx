// The window's dialogs. Each is a native dialog element, so Escape closes it
// and focus stays inside while it is open.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { Providers, Repositories, Sessions, Workspaces } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { Earlier } from "../bindings/github.com/AMohamed0/relay/internal/chat";
import type { DiffLine, Found } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Agent, Icon } from "./icons";
import { actions, byRecent, message } from "./state";
import type { Session, State, Workspace } from "./state";
import { StatusMark, since, states } from "./status";
import type { StateKey } from "./status";
import { Mini, providerName } from "./App";

export function Modal({ title, close, wide = false, children }: { title: string; close: () => void; wide?: boolean; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null);
  const backdropDown = useRef(false);
  // What the dialog holds is drawn once it is open. A field that asks for the
  // focus can only take it then: nothing inside a closed dialog can.
  const [shown, setShown] = useState(false);
  useLayoutEffect(() => {
    if (!ref.current!.open) ref.current!.showModal();
    setShown(true);
  }, []);
  return (
    <dialog
      ref={ref}
      className={wide ? "wide" : undefined}
      aria-labelledby="dialogTitle"
      onClose={close}
      onMouseDown={(event) => { backdropDown.current = event.target === ref.current; }}
      // Only close when both press and release landed on the backdrop itself.
      onClick={(event) => {
        if (backdropDown.current && event.target === ref.current) close();
        backdropDown.current = false;
      }}
    >
      <div className="modal">
        <div className="between">
          <h2 id="dialogTitle">{title}</h2>
          <Mini icon="x" label="Close" onClick={close} />
        </div>
        {shown && children}
      </div>
    </dialog>
  );
}

export function WorkspaceDialog({ close }: { close: () => void }) {
  const [create, setCreate] = useState(true);
  const [name, setName] = useState("");
  const [folder, setFolder] = useState("~/Developer");
  const [preview, setPreview] = useState({ path: "", name: "", problem: "" });
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState("");
  const folderInput = useRef<HTMLInputElement>(null);

  // Go works out where the request would land, so the form and the app can never disagree.
  useEffect(() => {
    let current = true;
    void Workspaces.Preview({ folder, create, name }).then(
      (result) => current && setPreview(result),
      (error) => current && setFailed(message(error)),
    );
    return () => {
      current = false;
    };
  }, [folder, create, name]);

  function mode(next: boolean) {
    setCreate(next);
    setFolder(next ? "~/Developer" : "");
    setFailed("");
    if (!next) folderInput.current?.focus();
  }

  async function choose() {
    setFailed("");
    try {
      const picked = await Workspaces.ChooseFolder();
      if (picked) setFolder(picked);
    } catch (error) {
      setFailed(message(error));
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || preview.problem) return;
    setBusy(true);
    setFailed("");
    try {
      await actions.addWorkspace({ folder, create, name });
      close();
    } catch (error) {
      setFailed(message(error));
      setBusy(false);
    }
  }

  // An empty form is not yet a mistake, so it shows the hint and not an error.
  const empty = create ? !name.trim() : !folder.trim();
  const problem = failed || (empty ? "" : preview.problem);
  const hint = problem || (create ? "Relay creates this folder." : "Open this folder in place. Files stay where they are.");
  return (
    <Modal title="New workspace" close={close}>
      <form id="workspaceForm" onSubmit={submit}>
        <fieldset>
          <legend>Folder</legend>
          <label>
            <input type="radio" name="mode" checked={create} onChange={() => mode(true)} />
            New folder
          </label>
          <label>
            <input type="radio" name="mode" checked={!create} onChange={() => mode(false)} />
            Existing folder
          </label>
        </fieldset>
        {create && (
          <label>
            Workspace name
            <input maxLength={80} placeholder="Atlas" required autoComplete="off" autoFocus value={name} onChange={(event) => setName(event.target.value)} />
          </label>
        )}
        <label>
          {create ? "Create in" : "Folder path"}
          <input ref={folderInput} required autoComplete="off" maxLength={512} placeholder="~/Developer/Atlas" value={folder} onChange={(event) => setFolder(event.target.value)} />
        </label>
        <div className="locations">
          <button type="button" className="line" onClick={() => setFolder(create ? "~/Developer" : "~/Developer/")}>
            Developer
          </button>
          <button type="button" className="line" onClick={() => setFolder(create ? "~/Desktop" : "~/Desktop/")}>
            Desktop
          </button>
          <button type="button" className="line" onClick={() => void choose()}>
            Browse
          </button>
        </div>
        <div className="pathBox">
          <Icon name="folder" />
          <output>{preview.path || (create && !name.trim() ? "Name the workspace to see its folder" : "Choose a folder")}</output>
        </div>
        <p id="hint" className={problem ? "red" : undefined} aria-live="polite">
          {hint}
        </p>
        <div className="buttons">
          <button type="button" onClick={close}>
            Cancel
          </button>
          <button type="submit" className="solid" disabled={busy || empty || !!preview.problem}>
            {create ? "Create workspace" : "Open workspace"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function arrowList(root: HTMLElement | null, key: string) {
  if (!root || (key !== "ArrowDown" && key !== "ArrowUp")) return false;
  const items = Array.from(root.querySelectorAll<HTMLElement>("input, button.searchResult:not(:disabled)"));
  if (!items.length) return false;
  const at = items.indexOf(document.activeElement as HTMLElement);
  const delta = key === "ArrowDown" ? 1 : -1;
  const next = at < 0 ? (delta > 0 ? 0 : items.length - 1) : (at + delta + items.length) % items.length;
  items[next].focus();
  return true;
}

// findWait is how long typing rests before conversations are searched.
const findWait = 250;

export function SearchDialog({ s, close }: { s: State; close: () => void }) {
  const [query, setQuery] = useState("");
  const boxRef = useRef<HTMLDivElement>(null);
  const wanted = query.trim().toLowerCase();
  // What was said in sessions is searched by Go, a moment after the typing rests.
  const [found, setFound] = useState<{ query: string; hits: Found[] } | null>(null);
  useEffect(() => {
    if (wanted.length < 2) {
      setFound(null);
      return;
    }
    let request: ReturnType<typeof Sessions.Find> | undefined;
    const timer = window.setTimeout(() => {
      request = Sessions.Find(wanted);
      request.then(
        (hits) => setFound({ query: wanted, hits }),
        () => undefined,
      );
    }, findWait);
    return () => {
      window.clearTimeout(timer);
      void request?.cancel?.();
    };
  }, [wanted]);
  const said = found?.query === wanted ? found.hits.filter((hit) => s.sessions.some((one) => one.id === hit.session && !one.ended)) : null;
  const matches = s.sessions
    .filter((session) => {
      if (session.ended) return false;
      const workspace = s.workspaces.find((w) => w.id === session.workspace)?.name ?? "";
      return [session.title, workspace, providerName(s, session.provider)].join(" ").toLowerCase().includes(wanted);
    })
    .sort(byRecent);
  const pick = (session: Session) => {
    actions.pick(session);
    close();
  };
  return (
    <Modal title="Find session" close={close}>
      <div ref={boxRef} onKeyDown={(event) => { if (arrowList(boxRef.current, event.key)) event.preventDefault(); }}>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            if (matches[0]) pick(matches[0]);
          }}
        >
          <input aria-label="Search sessions" placeholder="Search by task, workspace, provider or what was said" autoFocus autoComplete="off" value={query} onChange={(event) => setQuery(event.target.value)} />
        </form>
        <div className="resumelist">
          {matches.map((session) => (
            <button type="button" className="searchResult" key={session.id} onClick={() => pick(session)}>
              <Agent provider={session.provider} />
              <span>{session.title}</span>
              <small>{session.archived ? "Archived · " : ""}{s.workspaces.find((w) => w.id === session.workspace)?.name}</small>
            </button>
          ))}
          {matches.length === 0 && !said?.length && <p>{s.sessions.some((one) => !one.ended) ? (said === null && wanted.length >= 2 ? "Searching conversations." : "No matching sessions.") : "No sessions yet."}</p>}
          {said && said.length > 0 && (
            <>
              <div className="sectionTitle">In conversations</div>
              {said.map((hit, n) => {
                const session = s.sessions.find((one) => one.id === hit.session)!;
                return (
                  <button type="button" className="searchResult said" key={hit.session + "/" + n} onClick={() => pick(session)}>
                    <Agent provider={session.provider} />
                    <span>
                      <b>{session.title}</b>
                      <small>
                        {hit.who}: {hit.snippet}
                      </small>
                    </span>
                  </button>
                );
              })}
            </>
          )}
        </div>
      </div>
    </Modal>
  );
}

// The conversations the person had with a provider before in a workspace's
// folder, from the provider's own records: the ones its own /resume lists,
// had in its terminal or in Relay. Picking one starts a session that carries it on.
export function ResumeDialog({ s, workspace, provider, close }: { s: State; workspace: string; provider: string; close: () => void }) {
  const [earlier, setEarlier] = useState<Earlier[] | null>(null);
  const [query, setQuery] = useState("");
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const boxRef = useRef<HTMLDivElement>(null);
  const name = providerName(s, provider);
  // As in a new session, the conversation goes on in a folder of its own
  // unless the mode only reads. The providers find it by its ID from there.
  const startModes = s.providers.find((p) => p.id === provider)?.modes.filter((m) => !m.open) ?? [];
  const startMode = startModes.find((m) => m.id === s.modes[provider]) ?? startModes[0];
  const repository = Boolean(s.repos[workspace]?.repository);
  const [ownChoice, setOwnChoice] = useState<boolean | null>(null);
  const ownFolder = repository && (ownChoice ?? !(startMode?.id === "plan" || startMode?.id === "read-only"));
  useEffect(() => {
    let closed = false;
    Providers.Conversations(workspace, provider).then((list) => {
      if (!closed) setEarlier(list ?? []);
    }, (error) => {
      if (!closed) { setEarlier([]); setProblem(message(error)); }
    });
    return () => { closed = true; };
  }, [workspace, provider]);
  const wanted = query.trim().toLowerCase();
  const matches = (earlier ?? []).filter((one) => one.title.toLowerCase().includes(wanted));
  async function pick(one: Earlier) {
    if (busy) return;
    setBusy(true);
    setProblem("");
    // The session starts in the mode new sessions start in. A mode that skips the provider's checks is never that mode.
    try {
      await actions.start({ workspace, provider, mode: startMode?.id ?? "", model: "", effort: "", prompt: "", conversation: one.id, title: one.title, ownFolder });
      close();
    } catch (error) {
      setProblem(message(error));
      setBusy(false);
    }
  }
  return (
    <Modal title={"Resume a " + name + " conversation"} close={close}>
      <div ref={boxRef} onKeyDown={(event) => { if (arrowList(boxRef.current, event.key)) event.preventDefault(); }}>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            if (matches[0]) void pick(matches[0]);
          }}
        >
          <input aria-label="Search conversations" placeholder="Search by how it began or what it was named" autoFocus autoComplete="off" value={query} onChange={(event) => setQuery(event.target.value)} />
        </form>
        {repository && (
          <label className="ownfolder">
            <input type="checkbox" checked={ownFolder} disabled={busy} onChange={(event) => setOwnChoice(event.target.checked)} />
            <span>
              Carry it on in its own folder
              <small>{ownFolder ? "A new folder and branch made from your last commit. Edits you haven’t committed stay in your checkout." : "It carries on in your checkout, alongside anything already there."}</small>
            </span>
          </label>
        )}
        <div className="resumelist">
          {matches.map((one) => (
            <button type="button" className="searchResult" key={one.id} disabled={busy} onClick={() => void pick(one)}>
              <Agent provider={provider} />
              <span>{one.title}</span>
              <small>{since(one.updatedMs, Date.now())} ago</small>
            </button>
          ))}
          {earlier === null && <p>Reading {name}'s conversations…</p>}
          {earlier !== null && matches.length === 0 && !problem && <p>{earlier.length ? "No matching conversations." : name + " has no earlier conversations in this folder."}</p>}
        </div>
      </div>
      {problem && (
        <p className="problem" role="alert">
          {problem}
        </p>
      )}
    </Modal>
  );
}

export function StatusDialog({ s, close }: { s: State; close: () => void }) {
  const system = matchMedia("(prefers-reduced-motion: reduce)").matches;
  return (
    <Modal title="Session status" close={close}>
      {(Object.keys(states) as StateKey[]).map((key) => (
        <div className="keyline" key={key}>
          <StatusMark state={key} />
          <strong>{states[key].name}</strong>
          <small>{states[key].hint}</small>
        </div>
      ))}
      <label className="accept">
        <input type="checkbox" checked={system || s.still} disabled={system} onChange={(event) => actions.still(event.target.checked)} />
        {system ? "Reduce Motion is enabled on your device." : "Pause status animations"}
      </label>
      <div className="buttons">
        <button type="button" className="line" onClick={close}>
          Done
        </button>
      </div>
    </Modal>
  );
}

export function RenameDialog({ session, close }: { session: Session; close: () => void }) {
  const [title, setTitle] = useState(session.title);
  const [problem, setProblem] = useState("");
  async function submit(event: FormEvent) {
    event.preventDefault();
    try {
      await actions.rename(session.id, title);
      close();
    } catch (error) {
      setProblem(message(error));
    }
  }
  return (
    <Modal title="Rename session" close={close}>
      <form onSubmit={submit}>
        <label>
          Title
          <input maxLength={120} required autoFocus autoComplete="off" value={title} onChange={(event) => setTitle(event.target.value)} onFocus={(event) => event.target.select()} />
        </label>
        {problem && (
          <p className="problem" role="alert">
            {problem}
          </p>
        )}
        <div className="buttons">
          <button type="button" onClick={close}>
            Cancel
          </button>
          <button type="submit" className="solid" disabled={!title.trim()}>
            Rename
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function EndDialog({ session, close }: { session: Session; close: () => void }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  async function end() {
    setBusy(true);
    try {
      await actions.end(session.id);
      close();
    } catch (error) {
      setProblem(message(error));
      setBusy(false);
    }
  }
  return (
    <Modal title="End this session?" close={close}>
      <p>
        {session.live ? "Its program stops now. " : ""}
        “{session.title}” leaves the sidebar. Files in the workspace stay exactly as they are.
      </p>
      {problem && (
        <p className="problem" role="alert">
          {problem}
        </p>
      )}
      <div className="buttons">
        <button type="button" autoFocus onClick={close}>
          Keep session
        </button>
        <button type="button" className="line deny" disabled={busy} onClick={() => void end()}>
          End session
        </button>
      </div>
    </Modal>
  );
}

// ForgetDialog asks before a workspace leaves Relay. Only Relay's own list
// changes: the folder is never touched.
export function ForgetDialog({ s, workspace, close }: { s: State; workspace: Workspace; close: () => void }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const open = s.sessions.filter((session) => session.workspace === workspace.id && !session.ended).length;
  async function forget() {
    setBusy(true);
    try {
      await actions.removeWorkspace(workspace.id);
      close();
    } catch (error) {
      setProblem(message(error));
      setBusy(false);
    }
  }
  return (
    <Modal title={"Remove " + workspace.name + "?"} close={close}>
      <p>
        {workspace.name} leaves the sidebar. Its folder and every file in it stay exactly as they are, and you can open it again later.
      </p>
      <div className="pathBox">
        <Icon name="folder" />
        <code>{workspace.path}</code>
      </div>
      {open > 0 && (
        <p className="problem" role="alert">
          End its {open === 1 ? "session" : open + " sessions"} first. Relay never stops a program you did not ask it to stop.
        </p>
      )}
      {problem && (
        <p className="problem" role="alert">
          {problem}
        </p>
      )}
      <div className="buttons">
        <button type="button" autoFocus onClick={close}>
          Keep workspace
        </button>
        <button type="button" className="line deny" disabled={busy || open > 0} onClick={() => void forget()}>
          Remove workspace
        </button>
      </div>
    </Modal>
  );
}

// A session with a worktree of its own is compared with the commit it started from.
// opener names the session whose folder the file is opened from in VS Code, when it is installed.
export function DiffDialog({ workspace, path, session, opener, close }: { workspace: string; path: string; session?: string; opener?: string; close: () => void }) {
  const [lines, setLines] = useState<DiffLine[] | null>(null);
  const [problem, setProblem] = useState("");
  function openInVSCode(of: string) {
    setProblem("");
    Workspaces.OpenInVSCode(of, path).catch((error) => setProblem(message(error)));
  }
  useEffect(() => {
    let current = true;
    (session ? Repositories.SessionDiff(session, path) : Repositories.Diff(workspace, path)).then(
      (result) => current && setLines(result),
      (error) => current && setProblem(message(error)),
    );
    return () => {
      current = false;
    };
  }, [workspace, path, session]);
  return (
    <Modal title={path} close={close} wide>
      {problem && (
        <p className="problem" role="alert">
          {problem}
        </p>
      )}
      {!problem && lines === null && <p role="status">Reading the changes.</p>}
      {lines && lines.length === 0 && <p>This file has no changes to show. It may be empty, binary or only renamed.</p>}
      {lines && lines.length > 0 && (
        <div className="diff" role="group" aria-label={"Changes to " + path} tabIndex={0}>
          {lines.map((line, index) =>
            line.kind === "hunk" ? (
              <div className="hunk" key={index}>
                {line.text}
              </div>
            ) : (
              <div className={line.kind === "context" ? undefined : line.kind} key={index}>
                <em>{line.kind === "minus" ? line.old : line.new}</em>
                {line.kind === "plus" ? <i>+</i> : line.kind === "minus" ? <i>−</i> : " "} {line.text}
              </div>
            ),
          )}
        </div>
      )}
      <div className="buttons">
        {opener && (
          <button type="button" className="line" onClick={() => openInVSCode(opener)}>
            Open in VS Code
          </button>
        )}
        <button type="button" className="line" onClick={close}>
          Done
        </button>
      </div>
    </Modal>
  );
}
