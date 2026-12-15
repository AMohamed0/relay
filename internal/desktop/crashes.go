package desktop

import (
	"errors"
	"time"

	"github.com/AMohamed0/relay/internal/crash"
)

// Crashes lists the crash reports that are waiting to be reviewed. Each one
// is named by its ID, and only Relay's own saved reports can be touched.
type Crashes struct{ Backend *Backend }

// CrashReport is one pending report, scrubbed when it was saved.
type CrashReport struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Issue string `json:"issue"`
	// When is when the crash happened, in RFC 3339.
	When string `json:"when"`
}

func (c *Crashes) Pending() []CrashReport {
	reports := crash.List(c.Backend.Launcher.Support)
	out := make([]CrashReport, 0, len(reports))
	for _, r := range reports {
		out = append(out, CrashReport{
			ID: r.ID(), Text: r.Text(), Issue: r.IssueURL(),
			When: r.When.UTC().Format(time.RFC3339),
		})
	}
	return out
}

func (c *Crashes) Dismiss(id string) error {
	if err := crash.Remove(c.Backend.Launcher.Support, id); err != nil {
		return errors.New("Relay could not dismiss the crash report.")
	}
	return nil
}

func (c *Crashes) DismissAll() error {
	for _, r := range crash.List(c.Backend.Launcher.Support) {
		if err := crash.Remove(c.Backend.Launcher.Support, r.ID()); err != nil {
			return errors.New("Relay could not dismiss every crash report.")
		}
	}
	return nil
}

// Reveal shows the saved report in Finder.
func (c *Crashes) Reveal(id string) error {
	for _, r := range crash.List(c.Backend.Launcher.Support) {
		if r.ID() == id {
			return revealInFinder(r.Path())
		}
	}
	return errors.New("That crash report is no longer saved.")
}
