package desktop

import (
	"errors"
	"sync"

	"github.com/AMohamed0/relay/internal/crash"
)

// Crashes offers only the report that was pending when Relay opened.
type Crashes struct {
	mu     sync.Mutex
	report *crash.Report
}

type CrashReport struct {
	Text  string `json:"text"`
	Issue string `json:"issue"`
}

func (c *Crashes) Pending() *CrashReport {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.report == nil {
		return nil
	}
	return &CrashReport{Text: c.report.Text(), Issue: c.report.IssueURL()}
}

func (c *Crashes) Dismiss() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.report != nil {
		if err := c.report.Dismiss(); err != nil {
			return errors.New("Relay could not dismiss the crash report.")
		}
		c.report = nil
	}
	return nil
}
