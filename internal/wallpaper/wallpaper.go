// Package wallpaper keeps the picture, GIF or video behind Relay's window and
// has macOS show it there, under the page.
package wallpaper

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unsafe"
)

// Kind is what sort of wallpaper is shown.
type Kind string

const (
	None Kind = "none"
	// Ridges is Relay's own drawing: a sun behind mountains that drift past.
	Ridges  Kind = "ridges"
	Picture Kind = "picture"
	GIF     Kind = "gif"
	Video   Kind = "video"
)

// View is what the window asks to have behind it.
type View struct {
	Kind Kind `json:"kind"`
	// File names the copy in Relay's folder, for a picture, a GIF or a video.
	File string `json:"file"`
	// Day gives Ridges its light colours.
	Day bool `json:"day"`
	// Still holds everything that would move.
	Still bool `json:"still"`
}

// Chosen is a wallpaper of the person's own, copied into Relay's folder.
type Chosen struct {
	Kind Kind   `json:"kind"`
	File string `json:"file"`
	// Name is what the file was called where it was chosen.
	Name string `json:"name"`
	Tone
}

// Tone is how dark and how light a wallpaper gets, as sRGB colours. The page
// works out from it how much of the wallpaper can show behind text.
type Tone struct {
	Dark    [3]int `json:"dark"`
	Light   [3]int `json:"light"`
	Average [3]int `json:"average"`
}

// The largest files Relay copies, and the largest picture in them.
const (
	maxPicture = 60 << 20
	maxGIF     = 120 << 20
	maxVideo   = 600 << 20
	// maxSide bounds each side, and maxPixels the whole picture, so that a
	// small file cannot unpack into more memory than the Mac has.
	maxSide   = 20000
	maxPixels = 120_000_000
	// maxGIFPixels is lower, since every frame is unpacked as it plays.
	maxGIFPixels = 16_000_000
	// maxVideoPixels is 8K, with room for other shapes.
	maxVideoPixels = 36_000_000
)

const folder = "wallpaper"

// ours matches the names Relay gives its copies, and nothing with a path in it.
var ours = regexp.MustCompile(`^[0-9a-f]{16}\.(?:png|jpg|gif|webp|heic|mp4|mov)$`)

var errUnsupported = errors.New("cannot show that file. Choose a PNG, JPEG, HEIC, WebP, GIF, MP4 or MOV")

// sniff tells a file by its first bytes. Its name says nothing for certain.
func sniff(head []byte) (kind Kind, ext string) {
	h := string(head)
	switch {
	case strings.HasPrefix(h, "\x89PNG\r\n\x1a\n"):
		return Picture, ".png"
	case strings.HasPrefix(h, "\xff\xd8\xff"):
		return Picture, ".jpg"
	case strings.HasPrefix(h, "GIF87a"), strings.HasPrefix(h, "GIF89a"):
		return GIF, ".gif"
	case len(h) >= 12 && h[:4] == "RIFF" && h[8:12] == "WEBP":
		return Picture, ".webp"
	case len(h) >= 12 && h[4:8] == "ftyp":
		switch brand := h[8:12]; {
		case slices.Contains([]string{"heic", "heix", "heim", "heis", "mif1", "msf1", "hevc", "hevx"}, brand):
			return Picture, ".heic"
		case brand == "qt  ":
			return Video, ".mov"
		case slices.Contains([]string{"isom", "iso2", "iso4", "iso5", "iso6", "mp41", "mp42", "avc1", "M4V ", "M4VH", "M4VP", "MSNV", "dash"}, brand):
			return Video, ".mp4"
		}
	case len(h) >= 8 && (h[4:8] == "moov" || h[4:8] == "wide" || h[4:8] == "mdat"):
		// QuickTime files from before the format named itself.
		return Video, ".mov"
	}
	return "", ""
}

func limit(kind Kind) (int64, string) {
	switch kind {
	case GIF:
		return maxGIF, "120 MB"
	case Video:
		return maxVideo, "600 MB"
	}
	return maxPicture, "60 MB"
}

// Import copies a file the person chose into Relay's folder, once macOS has
// shown that it can be drawn. The copy before it stays until Keep is called.
func Import(support, source string) (Chosen, error) {
	if support == "" {
		return Chosen{}, errors.New("wallpaper folder is unavailable")
	}
	in, err := os.Open(source)
	if err != nil {
		return Chosen{}, errors.New("could not open the wallpaper file")
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return Chosen{}, errors.New("choose a file, not a folder")
	}
	head := make([]byte, 16)
	n, err := io.ReadFull(in, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return Chosen{}, errUnsupported
	}
	kind, ext := sniff(head[:n])
	if kind == "" {
		return Chosen{}, errUnsupported
	}
	most, words := limit(kind)
	if info.Size() > most {
		return Chosen{}, errors.New("that file is too large. Choose one under " + words)
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return Chosen{}, errors.New("could not read that file")
	}

	failed := errors.New("could not save that file")
	dir := filepath.Join(support, folder)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Chosen{}, failed
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return Chosen{}, failed
	}
	name := hex.EncodeToString(id[:]) + ext
	path := filepath.Join(dir, name)
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Chosen{}, failed
	}
	// The size is counted again as it is copied: the file may have grown.
	copied, err := io.Copy(out, io.LimitReader(in, most+1))
	if closed := out.Close(); err == nil {
		err = closed
	}
	if err != nil || copied > most {
		os.Remove(path)
		return Chosen{}, failed
	}
	tone, err := inspect(path, kind)
	if err != nil {
		os.Remove(path)
		return Chosen{}, err
	}
	return Chosen{Kind: kind, File: name, Name: title(source), Tone: tone}, nil
}

// Keep removes every copy Relay made except the named one, and nothing else.
func Keep(support, file string) {
	if support == "" {
		return
	}
	dir := filepath.Join(support, folder)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.Name() != file && ours.MatchString(entry.Name()) {
			os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

// title is the file's name as the window shows it.
func title(source string) string {
	name := []rune(strings.ToValidUTF8(filepath.Base(source), ""))
	if len(name) > 80 {
		name = append(name[:79], '…')
	}
	return string(name)
}

// resolve finds Relay's own copy of a wallpaper. The name comes from the page,
// so it can only be one Relay could have given.
func resolve(support string, v View) (string, error) {
	switch v.Kind {
	case None, Ridges:
		return "", nil
	case Picture, GIF, Video:
	default:
		return "", errors.New("unknown wallpaper type")
	}
	gone := errors.New("wallpaper is no longer available. Choose it again")
	if support == "" || !ours.MatchString(v.File) {
		return "", gone
	}
	path := filepath.Join(support, folder, v.File)
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return "", gone
	}
	return path, nil
}

// Install puts the wallpaper under the window's page, with nothing on it yet.
// It has to happen before the page first draws: WebKit may otherwise keep
// painting the page's background white.
func Install(window unsafe.Pointer) {
	if window != nil {
		install(window)
	}
}

// Show changes what is behind the window's page.
func Show(window unsafe.Pointer, support string, v View) error {
	path, err := resolve(support, v)
	if err != nil {
		return err
	}
	if window != nil {
		show(window, v, path)
	}
	return nil
}

// The size of the small pictures a wallpaper's tone is read from.
const (
	sampleWidth  = 48
	sampleHeight = 30
	sampleFrames = 8
)

// tone reads the tone off small RGBA pictures. The very darkest and lightest
// spots are left out: they are too small to have words on them.
func tone(pixels []byte) Tone {
	type pixel struct {
		rgb   [3]int
		light float64
	}
	const frame = sampleWidth * sampleHeight * 4
	t := Tone{Dark: [3]int{255, 255, 255}}
	darkest, lightest := 2.0, -1.0
	var sum [3]int
	count := 0
	for ; len(pixels) >= frame; pixels = pixels[frame:] {
		all := make([]pixel, 0, sampleWidth*sampleHeight)
		for i := 0; i < frame; i += 4 {
			rgb := [3]int{int(pixels[i]), int(pixels[i+1]), int(pixels[i+2])}
			all = append(all, pixel{rgb, luminance(rgb)})
			for c := range sum {
				sum[c] += rgb[c]
			}
		}
		count += len(all)
		slices.SortFunc(all, func(a, b pixel) int {
			switch {
			case a.light < b.light:
				return -1
			case a.light > b.light:
				return 1
			}
			return 0
		})
		if low := all[20]; low.light < darkest {
			t.Dark, darkest = low.rgb, low.light
		}
		if high := all[len(all)-21]; high.light > lightest {
			t.Light, lightest = high.rgb, high.light
		}
	}
	if count > 0 {
		for c := range sum {
			t.Average[c] = (sum[c] + count/2) / count
		}
	}
	return t
}
