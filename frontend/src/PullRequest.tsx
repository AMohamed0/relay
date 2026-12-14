import { useEffect, useState } from "react";
import { Browser } from "@wailsio/runtime";
import { Repositories, type PullRequest } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Icon } from "./icons";
import "./pull.css";

// The inspector owns the refresh. Leaving it, switching branches or changing
// credentials cancels the previous read, even if GitHub is slow to respond.
function usePull(workspace: string, task: string) {
  const [pull, setPull] = useState<PullRequest | null>(null);
  useEffect(() => {
    let request: ReturnType<typeof Repositories.PullRequest> | undefined;
    function cancel() {
      void request?.cancel?.();
      request = undefined;
    }
    function read() {
      cancel();
      if (document.hidden) return;
      const pending = Repositories.PullRequest(workspace, task);
      request = pending;
      pending.then(
        (result) => { if (pending === request) setPull(result); },
        () => { if (pending === request) setPull(null); },
      );
    }
    function changed() {
      setPull(null);
      read();
    }
    const initial = window.setTimeout(read, 150);
    const refresh = window.setInterval(read, 60_000);
    document.addEventListener("visibilitychange", read);
    window.addEventListener("relay:settings-changed", changed);
    return () => {
      window.clearTimeout(initial);
      window.clearInterval(refresh);
      document.removeEventListener("visibilitychange", read);
      window.removeEventListener("relay:settings-changed", changed);
      cancel();
    };
  }, [workspace, task]);
  return pull;
}

function label(state: string) {
  return state.slice(0, 1) + state.slice(1).toLowerCase().replaceAll("_", " ");
}

export function PullRequestCard({ workspace, task }: { workspace: string; task: string }) {
  const pull = usePull(workspace, task);
  const [failed, setFailed] = useState(false);
  if (!pull) return null;

  return (
    <section className="card pull">
      <div className="between">
        <h3>Pull request #{pull.number}</h3>
        <span className={pull.draft ? "role" : "role green"}>{pull.draft ? "Draft" : "Open"}</span>
      </div>
      <p>{pull.title}</p>
      <div className="owner">
        <Icon name="eye" />
        {pull.review ? label(pull.review) : "No review decision"}
      </div>
      {pull.total ? (
        <details key={pull.url}>
          <summary>
            <span className={pull.passing ? "green" : ""}><b>{pull.passing}</b> passing</span>
            <span className={pull.pending ? "amber" : ""}><b>{pull.pending}</b> pending</span>
            <span className={pull.failing ? "red" : ""}><b>{pull.failing}</b> failing</span>
            <Icon name="down" />
          </summary>
          <ul aria-label="GitHub checks">
            {pull.checks.map((check, index) => (
              <li key={index}><span>{check.name}</span><span>{label(check.state)}</span></li>
            ))}
          </ul>
          {pull.total > pull.checks.length && <span className="muted">Showing {pull.checks.length} of {pull.total} checks</span>}
        </details>
      ) : <p>No checks reported.</p>}
      <div className="actions">
        <button type="button" className="line" onClick={() => void Browser.OpenURL(pull.url).then(() => setFailed(false), () => setFailed(true))}>
          Open on GitHub <Icon name="arrow" />
        </button>
      </div>
      {failed && <p role="alert" className="problem">Could not open {pull.url}</p>}
    </section>
  );
}
