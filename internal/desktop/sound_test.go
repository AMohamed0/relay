package desktop

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/AMohamed0/relay/internal/integration"
)

func TestSoundPreferencesDefaultsAndValidation(t *testing.T) {
	dir := t.TempDir()
	prefs := integration.Load(dir, nil)
	got := prefs.Current()
	if got.SoundMode != integration.DefaultSoundMode || got.SoundInput != integration.DefaultSoundInput || got.SoundDone != integration.DefaultSoundDone || got.SoundVol != integration.DefaultSoundVol {
		t.Fatalf("unexpected defaults: %+v", got)
	}

	got.SoundInput = "custom:its-lit.mp3"
	got.SoundDone = "none"
	got.SoundMode = "always"
	got.SoundVol = 50
	if err := prefs.Save(got); err != nil {
		t.Fatalf("Save valid sound prefs: %v", err)
	}

	reloaded := integration.Load(dir, nil).Current()
	if reloaded.SoundInput != "custom:its-lit.mp3" || reloaded.SoundDone != "none" || reloaded.SoundMode != "always" || reloaded.SoundVol != 50 {
		t.Fatalf("unexpected reloaded prefs: %+v", reloaded)
	}

	bad := got
	bad.SoundInput = "custom:../etc/passwd.mp3"
	if err := prefs.Save(bad); err == nil {
		t.Fatal("accepted path traversal in SoundInput")
	}

	bad = got
	bad.SoundDone = "macos:NotARealSound"
	if err := prefs.Save(bad); err == nil {
		t.Fatal("accepted unknown macOS sound")
	}
}

func TestImportAndListCustomSounds(t *testing.T) {
	support := t.TempDir()
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "Travis Scott - It's Lit!.mp3")
	if err := os.WriteFile(src, []byte("ID3fake-audio-data"), 0o600); err != nil {
		t.Fatal(err)
	}

	id, err := ImportCustomSound(support, src)
	if err != nil {
		t.Fatalf("ImportCustomSound: %v", err)
	}
	if id != "custom:Travis Scott - Its Lit.mp3" {
		t.Fatalf("imported id = %q", id)
	}
	resolved, err := ResolveSoundPath(support, id)
	if err != nil {
		t.Fatalf("ResolveSoundPath: %v", err)
	}
	if _, err := os.Stat(resolved); err != nil {
		t.Fatalf("copied file missing at %s: %v", resolved, err)
	}
	list := ListCustomSounds(support)
	if !slices.Equal(list, []string{id}) {
		t.Fatalf("ListCustomSounds = %v, want [%s]", list, id)
	}

	badExt := filepath.Join(srcDir, "script.sh")
	if err := os.WriteFile(badExt, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportCustomSound(support, badExt); err == nil {
		t.Fatal("accepted unsupported extension .sh")
	}
}
