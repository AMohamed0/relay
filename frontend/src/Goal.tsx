// The check of a goal by another model: the tick that asks for it, and what
// it found. The check is a report. It decides nothing.
import { useEffect, useState } from "react";
import { Icon } from "./icons";
import { modelName } from "./models";
import { actions, message } from "./state";
import type { Session, State } from "./state";
import "./goal.css";

// These words after /goal ask about the goal or change its course. They set none.
const words = ["status", "edit", "pause", "resume", "clear", "stop", "off", "reset", "none", "cancel"];

// goalIn is the goal a draft sets, or empty. Only Codex replaces a goal with edit.
function goalIn(text: string, provider: string): string {
  const goal = /^\/goal\s+(\S[\s\S]*)$/i.exec(text)?.[1].trim() ?? "";
  if (/^edit\s/i.test(goal)) return provider === "codex" && goal.startsWith("edit ") ? goal.slice(5).trim() : "";
  return words.includes(goal.toLowerCase()) ? "" : goal;
}

// checkers names the other tools that can check a session's goal.
function checkers(s: State, provider: string): string {
  return s.providers.filter((p) => p.installed && p.id !== provider && ["claude", "codex"].includes(p.id)).map((p) => p.name).join(" or ");
}

// useGoalTick is the tick under a message box while a goal is typed in it. It
// is for that goal alone, so it is off again for the next one.
export function useGoalTick({ s, provider, text, offered }: { s: State; provider: string; text: string; offered: boolean }) {
  const [on, set] = useState(false);
  const who = checkers(s, provider);
  const goal = goalIn(text, provider) !== "";
  const shown = offered && who !== "" && goal;
  useEffect(() => {
    if (!text.trim()) set(false);
  }, [text]);
  return {
    on: on && shown,
    set,
    shown,
    box: shown && (
      <label className="goaltick">
        <input type="checkbox" checked={on} onChange={(event) => set(event.target.checked)} />
        <span>
          Have another model check it
          <small>When this session says the goal is met, {who} compares the result with it, once, on its own allowance. If something is missing, this session is told and works on it for one more turn.</small>
        </span>
      </label>
    ),
  };
}

// GoalPending says beside the message box that a goal will be checked.
export function GoalPending({ session, problem }: { session: Session; problem: (reason: string) => void }) {
  if (session.goal?.state !== "open") return null;
  return (
    <span className="around goalpending" title={"Another model checks this goal once it is met: " + session.goal.goal}>
      Checked when met
      <button type="button" className="mini" title="Don’t check this goal" aria-label="Don’t check this goal" onClick={() => void actions.dropGoalCheck(session.id).catch((error) => problem(message(error)))}>
        <Icon name="x" />
      </button>
    </span>
  );
}

function checkerName(s: State, session: Session): string {
  const checker = s.sessions.find((one) => one.id === session.goal?.checker);
  return (checker && modelName(s.providers, checker.provider, checker.model)) || session.goal?.model || "Another model";
}

// GoalNotice says in the session what the check does or found.
export function GoalNotice({ s, session }: { s: State; session: Session }) {
  const [all, setAll] = useState(false);
  const [problem, setProblem] = useState("");
  const check = session.goal;
  useEffect(() => {
    setAll(false);
    setProblem("");
  }, [check?.state, check?.report]);
  if (!check || check.state === "open" || session.ended) return null;
  const who = checkerName(s, session);
  const checker = s.sessions.find((one) => one.id === check.checker);
  const busy = check.state === "checking";
  const title = { checking: "Checking the goal", met: "Goal checked, nothing missing", missing: "Goal checked, something is missing", unchecked: "Goal not checked" }[check.state] ?? "";
  const long = check.report.length > 220 || check.report.split("\n").length > 3;
  return (
    <section className={"callout goalcheck" + (check.state === "missing" || check.state === "unchecked" ? " approval" : "")} aria-label={title}>
      <header>
        <h4>{title}</h4>
        {!busy && (
          <button type="button" className="mini" title="Dismiss" aria-label="Dismiss the goal check" onClick={() => void actions.dropGoalCheck(session.id).catch((error) => setProblem(message(error)))}>
            <Icon name="x" />
          </button>
        )}
      </header>
      <p className="goaltext" title={check.goal}>
        {check.state === "unchecked" ? "Goal: " : busy ? (checker ? who + " compares the result with: " : "Another model compares the result with: ") : who + " compared the result with: "}
        {check.goal}
      </p>
      {check.report && <p className={all || !long ? "goalreport" : "goalreport clamped"}>{check.report}</p>}
      {check.state === "missing" && (
        <small>{check.told ? "This session was sent the report to put right what holds up. The goal isn’t checked again." : "This session wasn’t running, so it wasn’t told. The report is in the Inbox."}</small>
      )}
      {(long || checker) && (
        <div className="buttons">
          {long && (
            <button type="button" className="link" aria-expanded={all} onClick={() => setAll(!all)}>
              {all ? "Show less" : "Read all"}
            </button>
          )}
          {checker && (
            <button type="button" className="link" onClick={() => actions.pick(checker)}>
              {busy ? "Follow the check" : "Open the check"}
            </button>
          )}
        </div>
      )}
      {problem && <p className="problem" role="alert">{problem}</p>}
    </section>
  );
}

// GoalLine is the check on a session's card on Home.
export function GoalLine({ s, session }: { s: State; session: Session }) {
  const check = session.goal;
  if (!check || check.state === "open") return null;
  const who = checkerName(s, session);
  const text = {
    checking: "Another model is checking its goal.",
    met: `Goal checked by ${who}: nothing missing.`,
    missing: `Goal checked by ${who}: something is missing.`,
    unchecked: "Its goal was not checked.",
  }[check.state];
  return (
    <p className={"goalline " + check.state} title={check.report || check.goal}>
      {text}
    </p>
  );
}
