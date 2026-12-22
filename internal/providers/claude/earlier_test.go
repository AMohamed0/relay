package claude

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The conversations Claude Code keeps for a folder are listed newest first,
// each by the title it was given or by how it began. A file that holds
// nothing the person said is left out, and so is another folder's.
func TestClaudeCodesOwnConversationsForAFolderAreListed(t *testing.T) {
	home := t.TempDir()
	folder := filepath.Join(home, ".claude", "projects", "-Users-sam-my-project")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(id, text string, age time.Duration) {
		path := filepath.Join(folder, id+".jsonl")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	write("10000000-0000-4000-8000-000000000001", `{"type":"mode","sessionId":"x"}
{"type":"user","isMeta":true,"message":{"role":"user","content":"<local-command-caveat>ignore</local-command-caveat>"}}
{"type":"user","isCompactSummary":true,"message":{"role":"user","content":"This session is being continued from a previous conversation."}}
{"type":"user","message":{"role":"user","content":"Fix the parser\nso that it reads dates"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Done."}]}}
`, 3*time.Hour)
	write("10000000-0000-4000-8000-000000000002", `{"type":"user","message":{"role":"user","content":"hello"}}
{"type":"ai-title","aiTitle":"Port the tests"}
`, time.Hour)
	write("10000000-0000-4000-8000-000000000003", `{"type":"mode","sessionId":"x"}
{"type":"user","message":{"role":"user","content":"<command-name>/clear</command-name>"}}
`, time.Minute)
	write("not a conversation", `{"type":"user","message":{"role":"user","content":"hello"}}`, time.Minute)

	got, err := Earlier(home, "/Users/sam/my.project", 10)
	if err != nil || len(got) != 2 || got[0].ID != "10000000-0000-4000-8000-000000000002" || got[0].Title != "Port the tests" ||
		got[1].Title != "Fix the parser so that it reads dates" || got[0].UpdatedMs <= got[1].UpdatedMs {
		t.Errorf("listed %+v, %v", got, err)
	}
	if got, _ := Earlier(home, "/Users/sam/my.project", 1); len(got) != 1 {
		t.Errorf("with a limit of one: %+v", got)
	}
	if got, err := Earlier(home, "/Users/sam/elsewhere", 10); err != nil || got != nil {
		t.Errorf("a folder Claude Code never ran in: %+v, %v", got, err)
	}
	if _, err := Earlier(home, "relative", 10); err == nil {
		t.Error("a relative folder was listed")
	}
}
