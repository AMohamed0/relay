package prompts

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Each provider's history is read in its own form, newest first. Claude
// Code and Antigravity recall by folder, and Codex recalls everything.
func TestWhatWasTypedInAProvidersTerminalIsRecalled(t *testing.T) {
	home := t.TempDir()
	b := Book{Home: home}
	write(t, b.path("claude"), `{"display":"fix the parser","pastedContents":{},"timestamp":1,"project":"/Users/sam/atlas","sessionId":"a"}
{"display":"in another folder","pastedContents":{},"timestamp":2,"project":"/Users/sam/other","sessionId":"b"}
not json
{"display":"run the tests","pastedContents":{},"timestamp":3,"project":"/Users/sam/atlas","sessionId":"a"}
{"display":"run the tests","pastedContents":{},"timestamp":4,"project":"/Users/sam/atlas","sessionId":"a"}
{"display":"  ","pastedContents":{},"timestamp":5,"project":"/Users/sam/atlas","sessionId":"a"}
`)
	write(t, b.path("codex"), `{"session_id":"t1","ts":1,"text":"first"}
{"session_id":"t2","ts":2,"text":"second\nline"}
`)
	write(t, b.path("antigravity"), `{"display":"map the columns","timestamp":1,"workspace":"/Users/sam/atlas","conversationId":"c"}
{"display":"elsewhere","timestamp":2,"workspace":"/Users/sam/other","conversationId":"d"}
`)
	for provider, want := range map[string][]string{
		"claude":      {"run the tests", "fix the parser"},
		"codex":       {"second\nline", "first"},
		"antigravity": {"map the columns"},
	} {
		got, err := b.Read(provider, "/Users/sam/atlas", 50)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: recalled %q, %v, want %q", provider, got, err, want)
		}
	}
	if got, _ := b.Read("codex", "", 1); !slices.Equal(got, []string{"second\nline"}) {
		t.Errorf("with a limit of one: %q", got)
	}
	if got, err := (Book{Home: t.TempDir()}).Read("claude", "/Users/sam/atlas", 50); err != nil || got != nil {
		t.Errorf("with no history file: %q, %v", got, err)
	}
	if _, err := b.Read("copilot", "", 50); err == nil {
		t.Error("an unknown provider has a history")
	}
}

// What the person sends from Relay is added in the provider's own form, so
// that the provider's terminal recalls it, and Relay reads it back.
func TestWhatIsSentFromRelayIsAddedInTheProvidersOwnForm(t *testing.T) {
	home := t.TempDir()
	b := Book{Home: home}
	at := time.UnixMilli(1_797_165_000_123)
	for _, provider := range []string{"claude", "codex", "antigravity"} {
		// Nothing is written for a provider that keeps no files here.
		if err := b.Add(provider, "/Users/sam/atlas", "c1", "too early", at); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(b.path(provider)); err == nil {
			t.Fatalf("%s: a history was made for a provider with no folder", provider)
		}
		write(t, b.path(provider), "")
		for _, text := range []string{"say \"hi\"\nand stop", "  ", strings.Repeat("x", longest+1)} {
			if err := b.Add(provider, "/Users/sam/atlas", "c1", text, at); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := b.Read(provider, "/Users/sam/atlas", 50); err != nil || !slices.Equal(got, []string{"say \"hi\"\nand stop"}) {
			t.Errorf("%s: read back %q, %v", provider, got, err)
		}
	}
	for provider, want := range map[string]string{
		"claude":      `{"display":"say \"hi\"\nand stop","pastedContents":{},"timestamp":1797165000123,"project":"/Users/sam/atlas","sessionId":"c1"}` + "\n",
		"codex":       `{"session_id":"c1","ts":1797165000,"text":"say \"hi\"\nand stop"}` + "\n",
		"antigravity": `{"display":"say \"hi\"\nand stop","timestamp":1797165000123,"workspace":"/Users/sam/atlas","conversationId":"c1"}` + "\n",
	} {
		if got, _ := os.ReadFile(b.path(provider)); string(got) != want {
			t.Errorf("%s: wrote %s\nwant  %s", provider, got, want)
		}
	}
}

// Codex can be told to keep no history. Relay then adds none either.
func TestNothingIsAddedForCodexWhenItKeepsNoHistory(t *testing.T) {
	b := Book{Home: t.TempDir()}
	b.CodexHome = filepath.Join(b.Home, "codex-home")
	write(t, b.path("codex"), "")
	write(t, filepath.Join(b.CodexHome, "config.toml"), "model = \"gpt\"\n[history]\npersistence = \"none\" # keep nothing\n[tui]\npersistence = \"save-all\"\n")
	if err := b.Add("codex", "", "t1", "hello", time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(b.path("codex")); len(got) != 0 {
		t.Errorf("wrote %q although Codex keeps no history", got)
	}
	write(t, filepath.Join(b.CodexHome, "config.toml"), "[history]\npersistence = \"save-all\"\n")
	if err := b.Add("codex", "", "t1", "hello", time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(b.path("codex")); !strings.Contains(string(got), `"text":"hello"`) {
		t.Errorf("wrote %q, want the prompt", got)
	}
}

// Only the end of a long history is read, from the first whole line on.
func TestOnlyTheEndOfALongHistoryIsRead(t *testing.T) {
	b := Book{Home: t.TempDir()}
	var long strings.Builder
	for long.Len() < tail+4096 {
		long.WriteString(`{"session_id":"t","ts":1,"text":"` + strings.Repeat("old ", 200) + `"}` + "\n")
	}
	long.WriteString(`{"session_id":"t","ts":2,"text":"newest"}` + "\n")
	write(t, b.path("codex"), long.String())
	got, err := b.Read("codex", "", 3)
	if err != nil || len(got) != 2 || got[0] != "newest" || !strings.HasPrefix(got[1], "old old") {
		t.Errorf("recalled %d prompts, first %.20q, %v", len(got), got, err)
	}
}
