package desktop

import "testing"

func TestOnlyFilesInsideASessionsFolderOpenInVSCode(t *testing.T) {
	folder := "/Users/me/Relay worktrees/fix parser"
	for path, want := range map[string]string{
		"":                  folder,
		"parser.go":         folder + "/parser.go",
		"cmd/relay/main.go": folder + "/cmd/relay/main.go",
		"a/../b.go":         folder + "/b.go",
	} {
		got, err := inside(folder, path)
		if err != nil || got != want {
			t.Errorf("inside(%q) = %q, %v; want %q", path, got, err, want)
		}
	}
	for _, path := range []string{"../other/secret", "..", "/etc/passwd", "a/../../b"} {
		if got, err := inside(folder, path); err == nil {
			t.Errorf("inside(%q) = %q, want it refused", path, got)
		}
	}
}

func TestVSCodeIsAskedWithItsOwnLink(t *testing.T) {
	got := vscodeLink("/Users/me/Relay worktrees/fix #2/café.go")
	want := "vscode://file/Users/me/Relay%20worktrees/fix%20%232/caf%C3%A9.go"
	if got != want {
		t.Errorf("vscodeLink = %q, want %q", got, want)
	}
}
