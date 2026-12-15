import { useEffect, useState } from "react";
import { Browser } from "@wailsio/runtime";
import { Repositories } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { PullState } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Icon } from "./icons";
import { Mini } from "./App";
import { message } from "./state";
import "./pull.css";

// The inspector owns the refresh. Leaving it, switching branches or changing
// credentials cancels the previous read, even if GitHub is slow to respond.
// retry asks again at once, from the refresh button or Try again.
function usePull(workspace: string, task: string) {
  const [read, setRead] = useState<PullState | undefined>(undefined);
  const [round, setRound] = useState(0);
  useEffect(() => {
    let request: ReturnType<typeof Repositories.PullRequest> | undefined;
    function cancel() {
      void request?.cancel?.();
      request = undefined;
    }
    function load() {
      cancel();
      if (document.hidden) return;
      const pending = Repositories.PullRequest(workspace, task);
      request = pending;
      pending.then(
        (result) => {
          if (pending === request) setRead(result);
        },
        (error) => {
          if (pending === request) setRead({ pull: null, problem: message(error) });
        },
      );
    }
    function changed() {
      setRead(undefined);
      load();
    }
    const initial = window.setTimeout(load, 150);
    const refresh = window.setInterval(load, 60_000);
    document.addEventListener("visibilitychange", load);
    window.addEventListener("relay:settings-changed", changed);
    return () => {
      window.clearTimeout(initial);
      window.clearInterval(refresh);
      document.removeEventListener("visibilitychange", load);
      window.removeEventListener("relay:settings-changed", changed);
      cancel();
    };
  }, [workspace, task, round]);
  return { read, retry: () => setRound((n) => n + 1) };
}

function label(state: string) {
  return state.slice(0, 1) + state.slice(1).toLowerCase().replaceAll("_", " ");
}

export function PullRequestCard({ workspace, task }: { workspace: string; task: string }) {
  const { read, retry } = usePull(workspace, task);
  const [failed, setFailed] = useState("");
  if (!read) return null;
  const pull = read.pull;

  function openLink(url: string) {
    void Browser.OpenURL(url).then(
      () => setFailed(""),
      () => setFailed(url),
    );
  }

  return (
    <section className="card pull">
      <div className="between">
        <h3>{pull ? `Pull request #${pull.number}` : "Pull request"}</h3>
        <div className="flex">
          {pull && <span className={pull.draft ? "role" : "role green"}>{pull.draft ? "Draft" : "Open"}</span>}
          <Mini icon="restart" label="Refresh pull request" onClick={retry} />
        </div>
      </div>
      {pull ? (
        <>
          <p>{pull.title}</p>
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
            <button type="button" className="line" onClick={retry}>
              Try again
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
