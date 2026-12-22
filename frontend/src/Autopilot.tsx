// The Autopilot page: who does what, what Relay may do without asking in the
// selected workspace, what it did today, and what it always stops for.
import { useEffect, useState } from "react";
import { Autopilot as Service } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { AutopilotStep, Route, RouteModel } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Agent, Icon } from "./icons";
import { actions, message } from "./state";
import type { State } from "./state";

// Only what Relay does today is listed.
const may = [
  "Give sessions Relay's built-in MCP tools so Claude Code, Codex and Antigravity can delegate work, ask for reviews, or run security checks on other harnesses",
  "Start a delegation a session asks for, without waiting for your yes. One that names its provider goes there as asked, and is not routed",
  "Give one feature to one model: the first on the list with room",
  "Let that model use its own helpers inside the feature",
  "Send easy, clearly defined work to the Quick list, at medium thinking",
  "Send very difficult, time-consuming work to the Hard list",
  "Right before a session pushes, have a model that did not write the change review it when it is large, and audit it when it touches sign-in, secrets, permissions or running programs",
  "Run those checks without a question to you: their provider's own automatic mode decides what they may run",
  "Deliver completed worker reports and the outcome of each check back to the session when at rest",
  "Move a feature up to the Hard list once, when its model cannot finish it",
  "Hand off at 5% of the limit in charge, from a checkpoint of the work as it stands",
  "Bring work back once a fresh reading shows the limit has reset, with more than 10% left",
];

const stops = [
  "A provider's own permission prompt. Its mode decides, not Relay",
  "Every listed model for a role out of allowance: the work stays where it is",
  "More than 3 moves of one piece of work, handoffs and returns together",
  "A task that still fails after moving up to the Hard list",
  "A check that cannot be done: the session asks you before it pushes",
  "A reset no fresh reading has shown. The clock alone brings nothing back",
  "A limit for one group of models. You review that return",
  "Merging, pushing and deleting. Relay does none of them. What a worker may do is its own provider's mode to decide",
  "A kind of work that is not on the lists, when a session asks for routing by kind",
  "A delegation that wants to delegate further. It is refused",
];

function Chip({ model }: { model: RouteModel }) {
  // With no reading there is no number to show, and none is made up.
  const left = model.blocked ? "blocked" : model.known ? Math.round(model.left) + "%" : "no reading";
  return (
    <span className={"model" + (model.blocked ? " off" : model.next ? " next" : "")}>
      <Agent provider={model.provider} />
      <b>{model.version || model.name}</b>
      <small className={model.low ? "amber" : undefined}>{left}</small>
    </span>
  );
}

const clock = (ms: number) => new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });
const titled = (kind: string) => kind.slice(0, 1).toUpperCase() + kind.slice(1);

export function Autopilot({ s }: { s: State }) {
  const workspace = s.workspaces.find((w) => w.id === s.workspace);
  const [routes, setRoutes] = useState<Route[]>([]);
  const [steps, setSteps] = useState<AutopilotStep[]>([]);
  const [problem, setProblem] = useState("");
  const on = workspace?.autopilot ?? false;
  const autoReview = workspace?.autoReview ?? true;
  const autoSecurity = workspace?.autoSecurity ?? true;
  const parked = s.sessions
    .filter((one) => one.parked)
    .map((one) => one.id)
    .join();

  useEffect(() => {
    let current = true;
    const read = () => {
      Service.Routes().then(
        (list) => current && setRoutes(list),
        (error) => current && setProblem(message(error)),
      );
      if (workspace) void Service.Steps(workspace.id).then(
        (list) => current && setSteps(list),
        (error) => current && setProblem(message(error)),
      );
    };
    read();
    // Limits and the log move while the person is elsewhere.
    window.addEventListener("focus", read);
    return () => {
      current = false;
      window.removeEventListener("focus", read);
    };
    // A new session or report is also when the log has a new line, and so is
    // work that moved between sessions that were there already. Go says when a
    // task changed only after the step is in the log, so that is read for too:
    // a worker's session can reach the window before its step is written.
  }, [workspace?.id, on, s.sessions.length, s.inbox.length, s.reports, parked]);

  async function set(next: boolean) {
    if (!workspace || next === on) return;
    setProblem("");
    try {
      await actions.autopilot(workspace.id, next);
    } catch (error) {
      setProblem(message(error));
    }
  }

  async function setGates(nextReview: boolean, nextSecurity: boolean) {
    if (!workspace || (nextReview === autoReview && nextSecurity === autoSecurity)) return;
    setProblem("");
    try {
      await actions.autopilotGates(workspace.id, nextReview, nextSecurity);
    } catch (error) {
      setProblem(message(error));
    }
  }

  return (
    <main>
      <div className="page">
        <div className="pagehead">
          <h1>
            Autopilot <span>{workspace ? (on ? "on for " + workspace.name : "off for " + workspace.name) : "off"}</span>
          </h1>
          <span className="gap" />
          <div className="seg" role="group" aria-label="Autopilot">
            <button type="button" className={on ? "chosen" : undefined} aria-pressed={on} disabled={!workspace} onClick={() => void set(true)}>
              On
            </button>
            <button type="button" className={on ? undefined : "chosen"} aria-pressed={!on} disabled={!workspace} onClick={() => void set(false)}>
              Ask me each time
            </button>
          </div>
        </div>
        {problem && (
          <p className="problem" role="alert">
            {problem}
          </p>
        )}
        <div className="autogrid">
          <div>
            <section className="card">
              <h3>
                Who does what<small>first model with room goes</small>
              </h3>
              {routes.map((route) => (
                <div className="route" key={route.role}>
                  <b>{route.role}</b>
                  <span>
                    {route.models.map((model, index) => (
                      <span key={model.name} className="step">
                        {index > 0 && <span aria-hidden="true">›</span>}
                        <Chip model={model} />
                      </span>
                    ))}
                  </span>
                  <small>{route.hint}</small>
                </div>
              ))}
            </section>
            <section className="card">
              <h3>
                Checks before a push<small>{on ? "active for " + workspace?.name : "turns on with Autopilot"}</small>
              </h3>
              <div className="gate">
                <b>Review</b>
                <span className="seg" role="group" aria-label="Review before a push">
                  <button type="button" className={autoReview ? "chosen" : undefined} aria-pressed={autoReview} disabled={!workspace || !on} onClick={() => void setGates(true, autoSecurity)}>
                    On
                  </button>
                  <button type="button" className={autoReview ? undefined : "chosen"} aria-pressed={!autoReview} disabled={!workspace || !on} onClick={() => void setGates(false, autoSecurity)}>
                    Off
                  </button>
                </span>
                <small>Another model reviews a change of 200 lines or more, tests not counted. Once, and again only after 200 more.</small>
              </div>
              <div className="gate">
                <b>Security audit</b>
                <span className="seg" role="group" aria-label="Security audit before a push">
                  <button type="button" className={autoSecurity ? "chosen" : undefined} aria-pressed={autoSecurity} disabled={!workspace || !on} onClick={() => void setGates(autoReview, true)}>
                    On
                  </button>
                  <button type="button" className={autoSecurity ? undefined : "chosen"} aria-pressed={!autoSecurity} disabled={!workspace || !on} onClick={() => void setGates(autoReview, false)}>
                    Off
                  </button>
                </span>
                <small>Another model audits a change of 50 lines or more that touches sign-in, secrets, permissions or running programs, and reports only high and medium risks. Once, and again only after 50 more.</small>
              </div>
            </section>
            <section className="card">
              <h3>Relay may, without asking</h3>
              <ul className="checks">
                {may.map((text) => (
                  <li key={text}>
                    <Icon name="check" />
                    <span>{text}</span>
                  </li>
                ))}
              </ul>
            </section>
          </div>
          <div>
            <section className="card">
              <h3>
                Done without asking<small>today</small>
              </h3>
              {!workspace ? (
                <p className="muted">Open a workspace to switch Autopilot on for it.</p>
              ) : !on ? (
                <p className="muted">Autopilot is off. Relay prepares each delegation and handoff and waits for your yes.</p>
              ) : steps.length === 0 ? (
                <p className="muted">Nothing yet today.</p>
              ) : (
                <ol className="log">
                  {steps.map((step, index) => (
                    <li key={index}>
                      <time>{clock(step.atMs)}</time>
                      <span>
                        <b>{titled(step.kind)}</b> · {step.text}
                      </span>
                    </li>
                  ))}
                </ol>
              )}
            </section>
            <section className="card">
              <h3>Relay still stops for</h3>
              <ul className="checks stop">
                {stops.map((text) => (
                  <li key={text}>
                    <Icon name="warn" />
                    <span>{text}</span>
                  </li>
                ))}
              </ul>
            </section>
          </div>
        </div>
      </div>
    </main>
  );
}
