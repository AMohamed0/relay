import { useEffect, useState } from "react";
import { Browser, Events } from "@wailsio/runtime";
import { RelayPullChanged } from "../bindings/events";
import { Repositories } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { PullState, PullUpdate } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Icon } from "./icons";
import { Mini } from "./App";
import { actions, message, type Session } from "./state";
import "./pull.css";

// Go owns linked PR polling (one stream per PR) and pushes RelayPullChanged.
// The inspector reads the shared cached snapshot on open, runs on-demand
// discovery for unlinked branches, and triggers a single refresh on click.
// own names a session that works in a folder of its own without a task: a PR
// from that folder's own branch is linked to it and watched like a task's.
function usePull(workspace: string, task: string, own: string) {
  const [read, setRead] = useState<PullState | undefined>(undefined);
  const [loading, setLoading] = useState(false);
  const [round, setRound] = useState(0);
  useEffect(() => {
    let request: ReturnType<typeof Repositories.PullRequest> | undefined;
    function cancel() {
      void request?.cancel?.();
      request = undefined;
    }
    function load(force = false) {
      cancel();
      setLoading(true);
      const pending = own
        ? Repositories.SessionPullRequest(own, force)
        : force
          ? Repositories.RefreshPullRequest(workspace, task)
          : Repositories.PullRequest(workspace, task);
      request = pending;
      pending.then(
        (result) => {
          if (pending === request) {
            setRead(result);
            setLoading(false);
          }
        },
        (error) => {
          if (pending === request) {
            setRead({ pull: null, problem: message(error) });
            setLoading(false);
          }
        },
      );
    }
    function changed() {
      setRead(undefined);
      load(false);
    }
    const initial = window.setTimeout(() => load(round > 0), round > 0 ? 0 : 150);
    const stopPull = Events.On(RelayPullChanged, (event) => {
      const update = event.data as PullUpdate | undefined;
      if (!update || update.workspace !== workspace) return;
      // A session's PR is linked to the session its folder was made for,
      // which after a handoff is not this one: read it again from Go.
      if (own && update.session) load(false);
      else if (!own && update.task === task) setRead(update.state);
    });
    window.addEventListener("relay:settings-changed", changed);
    return () => {
      window.clearTimeout(initial);
      stopPull();
      window.removeEventListener("relay:settings-changed", changed);
      cancel();
    };
  }, [workspace, task, own, round]);
  return { read, loading, retry: () => setRound((n) => n + 1) };
}

function label(state: string) {
  return state.slice(0, 1) + state.slice(1).toLowerCase().replaceAll("_", " ");
}

export function PullRequestCard({ workspace, task, own = "", sessions }: { workspace: string; task: string; own?: string; sessions: Session[] }) {
  const { read, loading, retry } = usePull(workspace, task, own);
  const [linkError, setLinkError] = useState("");
  const [linking, setLinking] = useState(false);
  const [failed, setFailed] = useState("");
  if (!read) return null;
  const pull = read.pull;

  if (pull?.ownerTask && !pull.linked) {
    const owner = sessions.find((s) => s.task === pull.ownerTask) ?? sessions.find((s) => s.id === pull.ownerTask);
    return <section className="card pull">
      <details>
        <summary>PR #{pull.number} · Linked to {owner && !owner.task ? "another session" : "another task"}</summary>
        <p>{pull.title}</p>
        {owner && <button className="line" type="button" onClick={() => actions.pick(owner)}>Open {owner.title}</button>}
      </details>
    </section>;
  }

  function openLink(url: string) {
    void Browser.OpenURL(url).then(
      () => setFailed(""),
      () => setFailed(url),
    );
  }

  const badgeText = !pull ? "" : pull.state === "MERGED" ? "Merged" : pull.state === "CLOSED" ? "Closed" : pull.draft ? "Draft" : "Open";
  const badgeClass = !pull ? "role" : pull.state === "MERGED" || (!pull.draft && pull.state !== "CLOSED") ? "role green" : "role";

  return (
    <section className="card pull">
      <div className="between">
        <h3>{pull ? `Pull request #${pull.number}` : "Pull request"}</h3>
        <div className="flex">
          {pull && <span className={badgeClass}>{badgeText}</span>}
          <Mini icon="restart" label="Refresh pull request" onClick={retry} />
        </div>
      </div>
      {pull ? (
        <>
          <p>{pull.title}</p>
          {task && !pull.linked && pull.state === "OPEN" && (
            <button type="button" className="line" disabled={linking} onClick={async () => {
              setLinking(true);
              setLinkError("");
              try {
                await Repositories.LinkPullRequest(workspace, task, pull.repo, pull.number);
                retry();
              } catch (error) {
                setLinkError(message(error));
              } finally {
                setLinking(false);
              }
            }}>Link to this task</button>
          )}
          {linkError && <p className="problem" role="alert">{linkError}</p>}
          <div className="owner">
            <Icon name="eye" />
            {pull.review ? label(pull.review) : "No review decision"}
          </div>
          {pull.mergeable === "MERGEABLE" && (
            <div className="owner">
              <Icon name="check" />
              <span className="green">Mergeable</span>
            </div>
          )}
          {pull.mergeable === "CONFLICTING" && (
            <div className="owner">
              <Icon name="warn" />
              <span className="red">Conflicts</span>
            </div>
          )}
          {pull.total ? (
            <details key={pull.url}>
              <summary>
                <span className={pull.passing ? "green" : ""}>
                  <b>{pull.passing}</b> passing
                </span>
                <span className={pull.pending ? "amber" : ""}>
                  <b>{pull.pending}</b> pending
                </span>
                <span className={pull.failing ? "red" : ""}>
                  <b>{pull.failing}</b> failing
                </span>
                <Icon name="down" />
              </summary>
              <ul aria-label="GitHub checks">
                {pull.checks.map((check, index) => (
                  <li key={index}>
                    {check.url ? (
                      <button type="button" className="checkLink" title={"Open " + check.name} onClick={() => openLink(check.url)}>
                        {check.name}
                      </button>
                    ) : (
                      <span>{check.name}</span>
                    )}
                    <span>{label(check.state)}</span>
                  </li>
                ))}
              </ul>
              {pull.total > pull.checks.length && <span className="muted">Showing {pull.checks.length} of {pull.total} checks</span>}
            </details>
          ) : (
            <p>No checks reported.</p>
          )}
          <div className="actions">
            <button type="button" className="line" onClick={() => openLink(pull.url)}>
              Open on GitHub <Icon name="arrow" />
            </button>
          </div>
        </>
      ) : (
        <>
          <p className="muted">{read.problem || "No pull request for this branch."}</p>
          <div className="actions">
            <button type="button" className="line" disabled={loading} onClick={retry}>
              {loading ? "Checking…" : "Try again"}
            </button>
          </div>
        </>
      )}
      {failed && (
        <p role="alert" className="problem">
          Could not open {failed}
        </p>
      )}
    </section>
  );
}
