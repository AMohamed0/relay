import { useEffect, useState } from "react";
import { Browser } from "@wailsio/runtime";
import { Crashes } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { CrashReport } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { Icon } from "./icons";
import "./crash.css";

export function CrashBanner() {
  const [report, setReport] = useState<CrashReport | null>(null);
  const [expanded, setExpanded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    void Crashes.Pending().then(setReport).catch(() => setReport(null));
  }, []);

  async function acknowledge(open: boolean) {
    if (!report || busy) return;
    setBusy(true);
    setError("");
    if (open) {
      try {
        await Browser.OpenURL(report.issue);
      } catch {
        setError("Could not open GitHub. The report is still on this Mac.");
        setBusy(false);
        return;
      }
    }
    try {
      await Crashes.Dismiss();
      setReport(null);
    } catch {
      setError("Could not dismiss the report.");
      setBusy(false);
    }
  }

  if (!report) return null;
  return (
    <section className="crashBanner" aria-label="Crash report">
      <div className="buttons">
        <span role="status"><Icon name="alert" /> Local crash report</span>
        <div className="buttons">
          <button type="button" aria-expanded={expanded} aria-controls="crashReport" onClick={() => setExpanded(!expanded)}>
            {expanded ? "Hide report" : "Review report"}
          </button>
          <button type="button" className="line" disabled={busy} onClick={() => void acknowledge(true)}>Open GitHub issue</button>
          <button type="button" disabled={busy} onClick={() => void acknowledge(false)}>Dismiss</button>
        </div>
      </div>
      <div id="crashReport" hidden={!expanded}>
        <p>GitHub receives this report when you open the issue draft.</p>
        <pre>{report.text}</pre>
      </div>
      {error && <p role="alert" className="red">{error}</p>}
    </section>
  );
}
