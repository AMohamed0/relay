package wallpaper

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func write(t *testing.T, path, data string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var all []string
	for _, entry := range entries {
		all = append(all, entry.Name())
	}
	return all
}

func TestAFileIsToldByItsFirstBytes(t *testing.T) {
	for _, one := range []struct {
		head string
		kind Kind
		ext  string
	}{
		{"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR", Picture, ".png"},
		{"\xff\xd8\xff\xe0\x00\x10JFIF", Picture, ".jpg"},
		{"GIF89a\x01\x00\x01\x00", GIF, ".gif"},
		{"RIFF\x10\x00\x00\x00WEBPVP8 ", Picture, ".webp"},
		{"\x00\x00\x00\x18ftypheic\x00\x00\x00\x00", Picture, ".heic"},
		{"\x00\x00\x00\x18ftypisom\x00\x00\x02\x00", Video, ".mp4"},
		{"\x00\x00\x00\x14ftypqt  \x00\x00\x00\x00", Video, ".mov"},
		{"\x00\x00\x00\x08wide\x00\x00\x00\x00mdat", Video, ".mov"},
		{"RIFF\x10\x00\x00\x00WAVEfmt ", "", ""},
		{"<svg xmlns='http:", "", ""},
		{"<!doctype html><s", "", ""},
		{"%PDF-1.7\n1 0 obj", "", ""},
		{"#!/bin/sh\necho hi", "", ""},
		{"", "", ""},
	} {
		if kind, ext := sniff([]byte(one.head)); kind != one.kind || ext != one.ext {
			t.Errorf("%q is taken for %q %q, want %q %q", one.head, kind, ext, one.kind, one.ext)
		}
	}
}

func TestWhatCannotBeAWallpaperLeavesNothingBehind(t *testing.T) {
	from := t.TempDir()
	large := write(t, filepath.Join(from, "large.png"), "\x89PNG\r\n\x1a\n")
	if err := os.Truncate(large, maxPicture+1); err != nil {
		t.Fatal(err)
	}
	for name, one := range map[string]struct{ path, says string }{
		"a script named .png": {write(t, filepath.Join(from, "script.png"), "#!/bin/sh\necho hi, this is a script\n"), "cannot show that file"},
		"an empty file":       {write(t, filepath.Join(from, "empty.gif"), ""), "cannot show that file"},
		"a file too large":    {large, "under 60 MB"},
		"a damaged picture":   {write(t, filepath.Join(from, "damaged.png"), "\x89PNG\r\n\x1a\nthis is no picture at all"), ""},
		"a folder":            {from, "not a folder"},
		"nothing":             {filepath.Join(from, "missing.png"), "could not open"},
	} {
		support := t.TempDir()
		chosen, err := Import(support, one.path)
		if err == nil || !strings.Contains(err.Error(), one.says) {
			t.Errorf("%s: %+v, %v; want an error with %q", name, chosen, err, one.says)
		}
		if left := names(t, filepath.Join(support, folder)); len(left) != 0 {
			t.Errorf("%s left %v in Relay's folder", name, left)
		}
	}
}

func TestOnlyRelaysOwnCopiesAreShown(t *testing.T) {
	support := t.TempDir()
	const kept = "0123456789abcdef.png"
	path := write(t, filepath.Join(support, folder, kept), "picture")
	outside := write(t, filepath.Join(support, "relay.db"), "private")
	if err := os.Symlink(outside, filepath.Join(support, folder, "fedcba9876543210.png")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(support, folder, "notes.png"), "not Relay's")

	if got, err := resolve(support, View{Kind: Picture, File: kept}); err != nil || got != path {
		t.Errorf("Relay's copy is %q, %v; want %q", got, err, path)
	}
	for _, file := range []string{"", "../relay.db", "notes.png", "fedcba9876543210.png", "/etc/hosts", "0123456789abcdef.png/../../relay.db", "0123456789abcdef.png\n", "ffffffffffffffff.png", "0123456789abcdef.sh"} {
		if got, err := resolve(support, View{Kind: Picture, File: file}); err == nil {
			t.Errorf("%q was found at %q", file, got)
		}
	}
	for _, kind := range []Kind{None, Ridges} {
		if got, err := resolve(support, View{Kind: kind, File: "../relay.db"}); err != nil || got != "" {
			t.Errorf("%s needs no file, got %q, %v", kind, got, err)
		}
	}
	if _, err := resolve(support, View{Kind: "page", File: kept}); err == nil {
		t.Error("a kind Relay does not know was accepted")
	}
}

func TestKeepDropsOnlyRelaysOtherCopies(t *testing.T) {
	support := t.TempDir()
	dir := filepath.Join(support, folder)
	for _, name := range []string{"0123456789abcdef.png", "fedcba9876543210.mp4", "notes.txt"} {
		write(t, filepath.Join(dir, name), "x")
	}
	Keep(support, "0123456789abcdef.png")
	if left := names(t, dir); !slices.Equal(left, []string{"0123456789abcdef.png", "notes.txt"}) {
		t.Errorf("after settling on one, the folder holds %v", left)
	}
	Keep(support, "")
	if left := names(t, dir); !slices.Equal(left, []string{"notes.txt"}) {
		t.Errorf("after settling on none, the folder holds %v", left)
	}
	Keep(t.TempDir(), "")
	Keep("", "")
}

func TestToneLeavesOutTheFewDarkestAndLightestSpots(t *testing.T) {
	frame := func(rgb [3]byte, spots int) []byte {
		data := make([]byte, 0, sampleWidth*sampleHeight*4)
		for i := range sampleWidth * sampleHeight {
			c := rgb
			if i < spots {
				c = [3]byte{255, 255, 255}
			}
			data = append(data, c[0], c[1], c[2], 255)
		}
		return data
	}
	got := tone(append(frame([3]byte{10, 20, 30}, 10), frame([3]byte{90, 100, 110}, 0)...))
	if got.Dark != [3]int{10, 20, 30} || got.Light != [3]int{90, 100, 110} {
		t.Errorf("the tone is %+v; want it from the darkest frame to the lightest, without the white spots", got)
	}
	if got.Average[0] < 50 || got.Average[0] > 52 {
		t.Errorf("the average is %v", got.Average)
	}
}
