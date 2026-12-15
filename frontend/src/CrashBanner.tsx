import { useEffect, useState } from "react";
import { Browser } from "@wailsio/runtime";
import { Crashes } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { CrashReport } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Icon } from "./icons";
import { message } from "./state";
import "./crash.css";

// CrashBanner works through the local crash reports one at a time: the newest
// is shown, and dismissing it brings up the next.
export function CrashBanner() {
  const [reports, setReports] = useState<CrashReport[]>([]);
  const [expanded, setExpanded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const report = reports[0];

  useEffect(() => {
    void Crashes.Pending().then(
      (pending) => setReports(pending ?? []),
      () => setReports([]),
    );
  }, []);

  // taken removes one report from the list once Go has let go of it.
  function taken(id: string) {
    setReports((list) => list.filter((one) => one.id !== id));
  }

  async function openIssue() {
    if (!report || busy) return;
    setBusy(true);
    setError("");
    try {
      await Browser.OpenURL(report.issue);
    } catch {
      setError("Could not open GitHub. The report is still on this Mac.");
      setBusy(false);
      return;
    }
    try {
      await Crashes.Dismiss(report.id);
      taken(report.id);
    } catch (failure) {
      setError(message(failure));
    }
    setBusy(false);
  }

  async function dismiss() {
    if (!report || busy) return;
    setBusy(true);
    setError("");
    try {
      await Crashes.Dismiss(report.id);
      taken(report.id);
    } catch (failure) {
      setError(message(failure));
    }
    setBusy(false);
  }

  async function dismissAll() {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await Crashes.DismissAll();
      setReports([]);
    } catch (failure) {
      setError(message(failure));
    }
    setBusy(false);
  }

  async function reveal() {
    if (!report) return;
    setError("");
    try {
      await Crashes.Reveal(report.id);
    } catch (failure) {
      setError(message(failure));
    }
  }

  if (!report) return null;
  const count = reports.length;
  return (
    <section className="crashBanner" aria-label="Crash report">
      <div className="buttons">
        <span role="status">
          <Icon name="alert" /> {count === 1 ? "Local crash report" : `${count} local crash reports`}
        </span>
        <div className="buttons">
          <button type="button" aria-expanded={expanded} aria-controls="crashReport" onClick={() => setExpanded(!expanded)}>
            {expanded ? "Hide report" : "Review report"}
          </button>
          <button type="button" className="line" onClick={() => void reveal()}>
            Reveal in Finder
          </button>
          <button type="button" className="line" disabled={busy} onClick={() => void openIssue()}>
            Open GitHub issue
          </button>
          <button type="button" disabled={busy} onClick={() => void dismiss()}>
            Dismiss
          </button>
          {count > 1 && (
            <button type="button" disabled={busy} onClick={() => void dismissAll()}>
              Dismiss all
            </button>
          )}
        </div>
      </div>
      <div id="crashReport" hidden={!expanded}>
        <p>GitHub receives this report when you open the issue draft.</p>
        <pre>{report.text}</pre>
      </div>
      {error && (
        <p role="alert" className="red">
          {error}
        </p>
      )}
    </section>
  );
}
