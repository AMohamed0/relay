// One task given to two models: what each side did, the review the person can
// have of both, and the button that keeps one. Relay keeps the one the person
// picks; the reviewer only advises, and starts only when they say so.
import { useEffect, useState } from "react";
import type { Comparison } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { providerName } from "./App";
import type { Dialog } from "./App";
import { Icon } from "./icons";
import { Markdown } from "./Markdown";
import { modelName } from "./models";
import { actions, message } from "./state";
import type { Session, State } from "./state";

// comparisonOf is the open comparison a session is one side of.
export function comparisonOf(s: State, session: string): Comparison | undefined {
  return s.comparisons.find((c) => c.first === session || c.second === session);
}

// partner is the other side of a session's open comparison, while it runs.
export function partner(s: State, session: Session): Session | undefined {
  const c = comparisonOf(s, session.id);
  if (!c) return undefined;
  const other = c.first === session.id ? c.second : c.first;
  return s.sessions.find((one) => one.id === other && !one.ended);
}

function letter(c: Comparison, session: string): string {
  return c.first === session ? "A" : "B";
}

function sideModel(s: State, id: string): string {
  const one = s.sessions.find((x) => x.id === id);
  return one ? modelName(s.providers, one.provider, one.model) : "";
}

// Offer asks whether a model should compare the two, and which. It starts nothing by itself.
function Offer({ s, comparison }: { s: State; comparison: Comparison }) {
  const offered = comparison.reviewers ?? [];
  const key = (one: { provider: string; model: string }) => one.provider + "/" + one.model;
  const [choice, setChoice] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const suggested = comparison.note ? undefined : offered[0];
  const reviewer = offered.find((one) => key(one) === choice) ?? suggested;
  async function run(work: () => Promise<void>) {
    setBusy(true);
    setProblem("");
    try {
      await work();
    } catch (error) {
      setProblem(message(error));
    }
    setBusy(false);
  }
  if (offered.length === 0) return <p>Both have finished. No other model is installed to compare them, so the pick is yours.</p>;
  return (
    <>
      <p>Both have finished. Have a model that wrote neither compare the two? It uses that model’s allowance.{comparison.note && " " + comparison.note}</p>
      <div className="ask">
        <select className="modepick" aria-label="Reviewer" value={reviewer ? key(reviewer) : ""} disabled={busy} onChange={(event) => setChoice(event.target.value)}>
          {!suggested && <option value="" disabled>Pick a reviewer</option>}
          {[...new Set(offered.map((one) => one.provider))].map((provider) => (
            <optgroup key={provider} label={providerName(s, provider)}>
              {offered.filter((one) => one.provider === provider).map((one) => (
                <option key={key(one)} value={key(one)}>
                  {one.name}
                  {one === suggested && " (suggested)"}
                </option>
              ))}
            </optgroup>
          ))}
        </select>
        <button type="button" className="solid" disabled={busy || !reviewer} onClick={() => reviewer && void run(() => actions.startReview(comparison.id, reviewer.provider, reviewer.model))}>
          {busy ? "Starting" : "Start review"}
        </button>
        <button type="button" className="line" disabled={busy} onClick={() => void run(() => actions.skipReview(comparison.id, true))}>
          Skip review
        </button>
      </div>
      {problem && (
        <p className="problem" role="alert">
          {problem}
        </p>
      )}
    </>
  );
}

// Verdict is the reviewer's word on a comparison, across both sides.
export function Verdict({ s, comparison }: { s: State; comparison: Comparison }) {
  const [more, setMore] = useState(false);
  const reviewer = s.sessions.find((one) => one.id === comparison.reviewer);
  const reviewing = reviewer ? modelName(s.providers, reviewer.provider, reviewer.model) : "The reviewer";
  useEffect(() => setMore(false), [comparison.verdict]);
  let body;
  if (!comparison.reviewer && comparison.ready && !comparison.skipped) {
    body = <Offer s={s} comparison={comparison} />;
  } else if (!comparison.reviewer && comparison.ready) {
    body = (
      <p>
        You’re comparing these yourself.{" "}
        <button type="button" className="link" onClick={() => void actions.skipReview(comparison.id, false)}>
          Have them reviewed
        </button>
      </p>
    );
  } else if (!comparison.reviewer) {
    body = <p>Once both have finished, you can have a model that wrote neither compare them.</p>;
  } else if (!comparison.verdict && !reviewer) {
    body = <p>The review is starting.</p>;
  } else if (!comparison.verdict) {
    body = (
      <p>
        {reviewing} is comparing both.{" "}
        <button type="button" className="link" onClick={() => reviewer && actions.pick(reviewer)}>
          Follow the review
        </button>
      </p>
    );
  } else {
    const picked = comparison.pick ? `${letter(comparison, comparison.pick)}, ${sideModel(s, comparison.pick)}` : "";
    body = (
      <>
        <p className="pick">{picked ? <>{reviewing} picks <b>{picked}</b></> : <>{reviewing} didn’t pick one</>}</p>
        <div className={more ? "reasons" : "reasons clamped"} tabIndex={more ? 0 : undefined} role={more ? "region" : undefined} aria-label={more ? "What the reviewer says" : undefined}>
          <Markdown text={comparison.verdict} />
        </div>
        <div className="buttons">
          <button type="button" className="link" onClick={() => setMore(!more)}>
            {more ? "Show less" : "Read all"}
          </button>
          {reviewer && (
            <button type="button" className="link" onClick={() => actions.pick(reviewer)}>
              Ask the reviewer
            </button>
          )}
        </div>
      </>
    );
  }
  return (
    <section className="verdict" aria-label="Review of both changes">
      <h4>
        <Icon name="eye" />
        Review
      </h4>
      {body}
    </section>
  );
}

// Side is one session's part of a comparison, at the top of its pane.
export function Side({ s, comparison, session, open }: { s: State; comparison: Comparison; session: Session; open: (dialog: Dialog) => void }) {
  const [files, setFiles] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const folder = s.folders[session.id];
  const changed = folder?.files ?? [];
  const added = changed.reduce((sum, f) => sum + f.added, 0);
  const removed = changed.reduce((sum, f) => sum + f.removed, 0);
  const other = comparison.first === session.id ? comparison.second : comparison.first;
  const picked = comparison.pick === session.id;
  const project = s.workspaces.find((w) => w.id === session.workspace)?.name ?? "your project";
  useEffect(() => {
    void actions.refreshFolder(session.id);
  }, [session.id]);
  async function keep() {
    setBusy(true);
    setProblem("");
    try {
      await actions.keep(comparison.id, session.id);
    } catch (error) {
      setProblem(message(error));
      setBusy(false);
    }
  }
  return (
    <section className={picked ? "side picked" : "side"} aria-label={`Change ${letter(comparison, session.id)}`}>
      <div className="sidehead">
        <span className="letter">{letter(comparison, session.id)}</span>
        <strong>{modelName(s.providers, session.provider, session.model)}</strong>
        {picked && <span className="pickmark">Reviewer’s pick</span>}
        <span className="gap" />
        {!confirming && (
          <button type="button" className={picked ? "solid" : "line"} disabled={busy} onClick={() => setConfirming(true)}>
            Keep this one
          </button>
        )}
      </div>
      <div className="sidestats">
        {folder === undefined ? (
          <span>Reading its folder</span>
        ) : folder === null ? (
          <span>Its folder can’t be read</span>
        ) : changed.length === 0 ? (
          <span>No files changed yet</span>
        ) : (
          <button type="button" className="link" aria-expanded={files} onClick={() => setFiles(!files)}>
            {changed.length === 1 ? "1 file" : `${changed.length} files`}
            <span className="green">+{added}</span>
            <span className="red">−{removed}</span>
          </button>
        )}
        {session.spent.turns > 0 && <span>{session.spent.tokens}</span>}
      </div>
      {files &&
        changed.map((file) => (
          <button type="button" className="file" key={file.path} title={"Show changes in " + file.path} onClick={() => open({ kind: "diff", workspace: session.workspace, path: file.path, session: session.id, opener: session.id })}>
            <Icon name="file" />
            <span className="name"><bdi>{file.path}</bdi></span>
            <span className="gap" />
            <span className="green">+{file.added}</span>
            <span className="red">−{file.removed}</span>
          </button>
        ))}
      {confirming && (
        <div className="confirm" role="group" aria-label="Keep this change">
          <p>
            {session.copied
              ? `Its changes go into ${project}, and this session carries on. ${letter(comparison, other)}, ${sideModel(s, other)}, ends and its copy is deleted.`
              : `This session carries on as usual. ${letter(comparison, other)}, ${sideModel(s, other)}, ends and its folder is removed with its changes; Git keeps its branch if it made commits.`}
          </p>
          <div className="buttons">
            <button type="button" className="solid" disabled={busy} onClick={() => void keep()}>
              Keep {letter(comparison, session.id)}
            </button>
            <button type="button" className="line" disabled={busy} onClick={() => setConfirming(false)}>
              Cancel
            </button>
          </div>
        </div>
      )}
      {problem && (
        <p className="problem" role="alert">
          {problem}
        </p>
      )}
    </section>
  );
}
