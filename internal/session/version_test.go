package session

import "testing"

func TestAProgramsVersionIsReadFromWhatItPrints(t *testing.T) {
	for out, want := range map[string]string{
		"2.1.353 (Claude Code)\n": "2.1.353",
		"codex-cli 0.179.0\n":     "0.179.0",
		"1.6.1\n":                 "1.6.1",
		"agy version 1.7.0-beta\nbuilt 2026-12-01\n": "1.7.0",
	} {
		if got, err := ParseVersion([]byte(out)); err != nil || got != want {
			t.Errorf("ParseVersion(%q) = %q, %v; want %q", out, got, err, want)
		}
	}
	for _, out := range []string{"", "unknown\n", "\n\nv\n"} {
		if got, err := ParseVersion([]byte(out)); err == nil {
			t.Errorf("ParseVersion(%q) = %q, want an error", out, got)
		}
	}
}
