package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/wallpaper"
)

func TestAThemeFileIsReadAsTextAndNothingElse(t *testing.T) {
	dir := t.TempDir()
	picked := ""
	a := &Appearance{Backend: &Backend{ChooseTheme: func() (string, error) { return picked, nil }}}
	put := func(name, data string) {
		picked = filepath.Join(dir, name)
		if err := os.WriteFile(picked, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("Ayu Mirage.conf", "background = #1f2430\n")
	if got, err := a.OpenTheme(); err != nil || got.Name != "Ayu Mirage" || got.Text != "background = #1f2430\n" {
		t.Errorf("the theme was read as %+v, %v", got, err)
	}
	for name, data := range map[string]string{
		"too long": strings.Repeat("a", maxThemeBytes+1),
		"binary":   "bplist00\x00\x01",
		"not text": "\xff\xfe\x00b",
	} {
		put(name, data)
		if got, err := a.OpenTheme(); err == nil {
			t.Errorf("a theme that is %s was read as %d bytes", name, len(got.Text))
		}
	}
	picked = dir
	if _, err := a.OpenTheme(); err == nil {
		t.Error("a folder was read as a theme")
	}
	picked = ""
	if got, err := a.OpenTheme(); err != nil || got != (ThemeFile{}) {
		t.Errorf("a change of mind gave %+v, %v", got, err)
	}
}

func TestAThemeIsSavedWhereThePersonSays(t *testing.T) {
	dir := t.TempDir()
	suggested, place := "", true
	a := &Appearance{Backend: &Backend{PlaceTheme: func(name string) (string, error) {
		suggested = name
		if !place {
			return "", nil
		}
		return filepath.Join(dir, name), nil
	}}}
	if saved, err := a.SaveTheme("../Night: one", "{}"); err != nil || !saved {
		t.Fatalf("saving gave %v, %v", saved, err)
	}
	if strings.ContainsAny(suggested, `/\:`) || strings.HasPrefix(suggested, ".") || !strings.HasSuffix(suggested, ".relaytheme") {
		t.Errorf("the suggested name is %q", suggested)
	}
	if data, err := os.ReadFile(filepath.Join(dir, suggested)); err != nil || string(data) != "{}" {
		t.Errorf("the file holds %q, %v", data, err)
	}
	place = false
	if saved, err := a.SaveTheme("", "{}"); err != nil || saved || suggested != "Theme.relaytheme" {
		t.Errorf("a change of mind gave %v, %v under the name %q", saved, err, suggested)
	}
}

func TestAWallpaperNobodyPickedChangesNothing(t *testing.T) {
	a := &Appearance{Backend: &Backend{ChooseWallpaper: func() (string, error) { return "", nil }}}
	if got, err := a.ChooseWallpaper(); err != nil || got != (wallpaper.Chosen{}) {
		t.Errorf("a change of mind gave %+v, %v", got, err)
	}
	refused := errors.New("no dialog")
	a.Backend.ChooseWallpaper = func() (string, error) { return "", refused }
	if _, err := a.ChooseWallpaper(); !errors.Is(err, refused) {
		t.Errorf("the dialog's own error came back as %v", err)
	}
}
