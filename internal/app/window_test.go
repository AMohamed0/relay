package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestSavedFrameRoundTripsAndDamagedFilesFallBack(t *testing.T) {
	dir := t.TempDir()
	if _, ok := loadFrame(dir); ok {
		t.Fatal("a missing file restored a frame")
	}
	want := frame{X: 40, Y: 60, Width: 1200, Height: 800}
	if err := saveFrame(dir, want); err != nil {
		t.Fatal(err)
	}
	if got, ok := loadFrame(dir); !ok || got != want {
		t.Fatalf("restored %+v, %v", got, ok)
	}
	path := filepath.Join(dir, windowFile)
	for _, damaged := range []string{"{", `{"x":1,"width":10,"height":10}`, `{"width":99999999,"height":900}`, `[]`} {
		if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok := loadFrame(dir); ok {
			t.Errorf("accepted %s", damaged)
		}
	}
}

func TestFrameMustShowOnAScreen(t *testing.T) {
	screens := []*application.Screen{
		{Bounds: application.Rect{X: 0, Y: 0, Width: 1512, Height: 982}},
		{Bounds: application.Rect{X: 1512, Y: 0, Width: 1920, Height: 1080}},
	}
	for _, c := range []struct {
		f    frame
		want bool
	}{
		{frame{X: 100, Y: 100, Width: 1440, Height: 900}, true},
		{frame{X: 1600, Y: 100, Width: 1200, Height: 800}, true},
		{frame{X: 1400, Y: 100, Width: 1440, Height: 900}, true},
		{frame{X: 4000, Y: 100, Width: 1440, Height: 900}, false},
		{frame{X: -3000, Y: 100, Width: 1440, Height: 900}, false},
		{frame{X: 1500, Y: 1000, Width: 1440, Height: 900}, false},
	} {
		if got := onScreen(c.f, screens); got != c.want {
			t.Errorf("onScreen(%+v) = %v", c.f, got)
		}
	}
	if onScreen(frame{X: 0, Y: 0, Width: 1440, Height: 900}, nil) {
		t.Error("no screens known, yet the frame counted as on one")
	}
}
