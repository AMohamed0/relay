package desktop

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/integration"
)

const maxCustomSoundBytes = 5 << 20

var allowedSoundExts = []string{".mp3", ".m4a", ".wav", ".aiff", ".aif", ".caf"}

// PlaySound previews one built-in or imported custom sound at the requested volume (1..100).
func (s *Settings) PlaySound(id string, volume int) error {
	return PlaySoundID(s.soundSupport(), id, volume)
}

// ChooseSound opens the system audio file dialog, copies the chosen clip into
// Relay's sounds folder, and returns its "custom:<filename>" ID.
func (s *Settings) ChooseSound() (string, error) {
	if s.Backend == nil || s.Backend.ChooseAudio == nil {
		return "", errors.New("No audio file dialog is available.")
	}
	picked, err := s.Backend.ChooseAudio()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(picked) == "" {
		return "", nil
	}
	return ImportCustomSound(s.soundSupport(), picked)
}

// CustomSounds returns the IDs ("custom:<filename>") of imported clips saved in Relay.
func (s *Settings) CustomSounds() []string {
	return ListCustomSounds(s.soundSupport())
}

// SetActiveSession tells Relay which session is currently on screen so
// background-or-inactive sound alerts stay quiet for the session you're viewing.
func (s *Settings) SetActiveSession(id string) {
	if s.Backend != nil {
		s.Backend.SetActiveSession(id)
	}
}

func (s *Settings) soundSupport() string {
	if s.Backend != nil && s.Backend.Launcher != nil {
		return s.Backend.Launcher.Support
	}
	return ""
}

// PlaySoundID resolves id and plays it natively on macOS.
func PlaySoundID(support, id string, volume int) error {
	if id == "" || id == "none" {
		return nil
	}
	if !integration.ValidSound(id) {
		return errors.New("That notification sound is not supported.")
	}
	path, err := ResolveSoundPath(support, id)
	if err != nil {
		return err
	}
	if volume <= 0 {
		volume = integration.DefaultSoundVol
	}
	if volume > 100 {
		volume = 100
	}
	return playSoundFile(path, float32(volume)/100.0)
}

// ResolveSoundPath maps a validated sound ID to a local audio file on disk.
func ResolveSoundPath(support, id string) (string, error) {
	if name, ok := strings.CutPrefix(id, "macos:"); ok {
		if !integration.ValidSound(id) {
			return "", errors.New("Unknown macOS system sound.")
		}
		return filepath.Join("/System/Library/Sounds", name+".aiff"), nil
	}
	if file, ok := strings.CutPrefix(id, "custom:"); ok {
		if !integration.ValidSound(id) {
			return "", errors.New("Invalid custom sound name.")
		}
		if support == "" {
			return "", errors.New("Relay's sounds folder is unavailable.")
		}
		path := filepath.Join(support, "sounds", file)
		if _, err := os.Stat(path); err != nil {
			return "", errors.New("That custom sound file is no longer saved in Relay.")
		}
		return path, nil
	}
	return "", errors.New("Unknown notification sound.")
}

// ImportCustomSound copies a user-selected audio clip into <support>/sounds/
// under a sanitized filename so it stays available even if the source is moved.
func ImportCustomSound(support, source string) (string, error) {
	if support == "" {
		return "", errors.New("Relay's sounds folder is unavailable.")
	}
	info, err := os.Stat(source)
	if err != nil {
		return "", errors.New("Relay could not read that audio file.")
	}
	if info.IsDir() {
		return "", errors.New("Choose an audio file, not a folder.")
	}
	if info.Size() == 0 {
		return "", errors.New("That audio file is empty.")
	}
	if info.Size() > maxCustomSoundBytes {
		return "", errors.New("Choose an audio clip under 5 MB.")
	}
	ext := strings.ToLower(filepath.Ext(source))
	if !slices.Contains(allowedSoundExts, ext) {
		return "", errors.New("Choose an MP3, M4A, WAV, AIFF, or CAF audio file.")
	}
	safe := sanitizeSoundFilename(filepath.Base(source), ext)
	dir := filepath.Join(support, "sounds")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", errors.New("Relay could not create its sounds folder.")
	}
	in, err := os.Open(source)
	if err != nil {
		return "", errors.New("Relay could not open that audio file.")
	}
	defer func() { _ = in.Close() }()
	tmp, err := os.CreateTemp(dir, ".sound-*")
	if err != nil {
		return "", errors.New("Relay could not save that audio file.")
	}
	tmpName := tmp.Name()
	n, copyErr := io.Copy(tmp, io.LimitReader(in, maxCustomSoundBytes+1))
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil || n > maxCustomSoundBytes {
		_ = os.Remove(tmpName)
		return "", errors.New("Relay could not save that audio file.")
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		_ = os.Remove(tmpName)
		return "", errors.New("Relay could not save that audio file.")
	}
	dest := filepath.Join(dir, safe)
	if err := os.Rename(tmpName, dest); err != nil {
		_ = os.Remove(tmpName)
		return "", errors.New("Relay could not save that audio file.")
	}
	return "custom:" + safe, nil
}

// ListCustomSounds lists imported custom sounds in <support>/sounds/ sorted by name.
func ListCustomSounds(support string) []string {
	if support == "" {
		return []string{}
	}
	entries, err := os.ReadDir(filepath.Join(support, "sounds"))
	if err != nil {
		return []string{}
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		id := "custom:" + entry.Name()
		if integration.ValidSound(id) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

func sanitizeSoundFilename(base, ext string) string {
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	var b strings.Builder
	for _, r := range stem {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == ' ':
			b.WriteRune(r)
		case r == '.':
			b.WriteByte('-')
		}
		if b.Len() >= 80 {
			break
		}
	}
	clean := strings.Trim(b.String(), " .-_")
	if clean == "" {
		clean = "custom-sound"
	}
	candidate := clean + ext
	if !integration.ValidSound("custom:" + candidate) {
		return "custom-sound" + ext
	}
	return candidate
}
