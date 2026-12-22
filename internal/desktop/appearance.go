package desktop

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/AMohamed0/relay/internal/wallpaper"
)

// Appearance reads and writes the files behind the window's look: wallpapers
// and themes. What is chosen is kept by the window, with its layout.
type Appearance struct{ Backend *Backend }

// maxThemeBytes is far more than any theme needs.
const maxThemeBytes = 256 << 10

// ThemeFile is a theme the person picked, as text for the window to read.
type ThemeFile struct {
	// Name is the file's name without its ending.
	Name string `json:"name"`
	Text string `json:"text"`
}

func (a *Appearance) support() string {
	if a.Backend != nil && a.Backend.Launcher != nil {
		return a.Backend.Launcher.Support
	}
	return ""
}

// ChooseWallpaper asks for a picture, GIF or video and keeps a copy of it. No
// kind in the answer means the person changed their mind.
func (a *Appearance) ChooseWallpaper() (wallpaper.Chosen, error) {
	if a.Backend.ChooseWallpaper == nil {
		return wallpaper.Chosen{}, errors.New("No file dialog is available")
	}
	picked, err := a.Backend.ChooseWallpaper()
	if err != nil || picked == "" {
		return wallpaper.Chosen{}, err
	}
	return wallpaper.Import(a.support(), picked)
}

// KeepWallpaper drops the copies of wallpapers the person did not settle on.
// No name drops them all.
func (a *Appearance) KeepWallpaper(file string) { wallpaper.Keep(a.support(), file) }

// ShowWallpaper changes what is behind the window's page.
func (a *Appearance) ShowWallpaper(v wallpaper.View) error {
	if a.Backend.ShowWallpaper == nil {
		return nil
	}
	return a.Backend.ShowWallpaper(v)
}

// OpenTheme asks for a theme file: one of Relay's own, or a terminal's. No
// text in the answer means the person changed their mind.
func (a *Appearance) OpenTheme() (ThemeFile, error) {
	if a.Backend.ChooseTheme == nil {
		return ThemeFile{}, errors.New("No file dialog is available")
	}
	picked, err := a.Backend.ChooseTheme()
	if err != nil || picked == "" {
		return ThemeFile{}, err
	}
	file, err := os.Open(picked)
	if err != nil {
		return ThemeFile{}, errors.New("Relay could not open that file")
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return ThemeFile{}, errors.New("Choose a theme file, not a folder")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxThemeBytes+1))
	if err != nil {
		return ThemeFile{}, errors.New("Relay could not read that file")
	}
	if len(data) > maxThemeBytes || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return ThemeFile{}, errors.New("That is not a theme Relay can read")
	}
	base := filepath.Base(picked)
	return ThemeFile{Name: strings.TrimSuffix(base, filepath.Ext(base)), Text: string(data)}, nil
}

// SaveTheme asks where to put a theme and writes it there. It says whether
// the person went through with it.
func (a *Appearance) SaveTheme(name, text string) (bool, error) {
	if a.Backend.PlaceTheme == nil {
		return false, errors.New("No file dialog is available")
	}
	if len(text) > maxThemeBytes {
		return false, errors.New("That theme is too large to save")
	}
	path, err := a.Backend.PlaceTheme(themeFilename(name))
	if err != nil || path == "" {
		return false, err
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return false, errors.New("Relay could not save the theme there")
	}
	return true, nil
}

// themeFilename suggests a file name for a theme, with nothing in it that
// means something in a path.
func themeFilename(name string) string {
	clean := strings.Trim(strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`/\:`, r) {
			return '-'
		}
		return r
	}, name), " .-")
	if clean == "" {
		clean = "Theme"
	}
	return clean + ".relaytheme"
}
