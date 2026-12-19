package events

import (
	"strings"
	"testing"
)

// A conversation ID comes in a report and goes back out as an argument to
// the provider's program. Nothing that could be read as an option, or as
// anything but a name, is accepted.
func TestSafeIDAcceptsOnlyWhatCanBeNothingButAName(t *testing.T) {
	for _, id := range []string{
		"10000000-0000-4000-8000-000000000003", "01900000-0000-7000-8000-000000000001", "cx-1", "ag_1", "a.b", "7",
	} {
		if !SafeID(id) {
			t.Errorf("%q was refused", id)
		}
	}
	for _, id := range []string{
		"", "--dangerously-bypass-approvals-and-sandbox", "-c", "--model=x", ".hidden", "_x", "a b", "a\nb", "a/b", "a;b", "a$(b)", "a=b",
		"é", strings.Repeat("a", 129),
	} {
		if SafeID(id) {
			t.Errorf("%q was accepted", id)
		}
	}
}

func TestQuotaRequiresProviderRejection(t *testing.T) {
	for provider, detail := range map[string]string{"antigravity": "Individual quota reached", "claude": "You've hit your limit · resets at 2pm", "codex": "You've hit your usage limit. Try again later."} {
		for _, kind := range []Kind{TurnEnded, ToolStarted, ToolFinished, PromptSubmitted, TurnFailed} {
			e := Event{Provider: provider, Kind: kind, Detail: detail}
			if e.QuotaRejected() != (kind == TurnFailed) {
				t.Errorf("%s %s", provider, kind)
			}
			e.Detail = "quoted: " + detail
			if e.QuotaRejected() {
				t.Error("matched quotation")
			}
		}
	}
}
