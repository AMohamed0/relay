//go:build cgo

package wallpaper

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// plain is a picture in one colour with a band of another across the top.
func plain(width, height int, all, band color.Color) *image.Paletted {
	img := image.NewPaletted(image.Rect(0, 0, width, height), color.Palette{all, band})
	draw.Draw(img, image.Rect(0, 0, width, height/3), image.NewUniform(band), image.Point{}, draw.Src)
	return img
}

func near(a, b [3]int) bool {
	for i := range a {
		if d := a[i] - b[i]; d < -6 || d > 6 {
			return false
		}
	}
	return true
}

func TestAWallpaperIsCopiedAndItsToneRead(t *testing.T) {
	night, sun := color.RGBA{20, 30, 60, 255}, color.RGBA{250, 200, 120, 255}
	encode := func(write func(*bytes.Buffer) error) string {
		var b bytes.Buffer
		if err := write(&b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	still := plain(300, 200, night, sun)
	moving := &gif.GIF{Image: []*image.Paletted{plain(60, 40, night, night), plain(60, 40, sun, sun)}, Delay: []int{5, 5}}
	from := t.TempDir()
	for _, one := range []struct {
		name string
		data string
		kind Kind
		ext  string
	}{
		// The ending says one thing and the file another: the file is right.
		{"Évening at sea.jpg", encode(func(b *bytes.Buffer) error { return png.Encode(b, still) }), Picture, ".png"},
		{"photo.jpeg", encode(func(b *bytes.Buffer) error { return jpeg.Encode(b, still, nil) }), Picture, ".jpg"},
		{"loop.gif", encode(func(b *bytes.Buffer) error { return gif.EncodeAll(b, moving) }), GIF, ".gif"},
	} {
		support := t.TempDir()
		source := write(t, filepath.Join(from, one.name), one.data)
		got, err := Import(support, source)
		if err != nil {
			t.Errorf("%s: %v", one.name, err)
			continue
		}
		if got.Kind != one.kind || !strings.HasSuffix(got.File, one.ext) || got.Name != one.name {
			t.Errorf("%s was kept as %+v", one.name, got)
		}
		if !near(got.Dark, [3]int{20, 30, 60}) || !near(got.Light, [3]int{250, 200, 120}) {
			t.Errorf("the tone of %s is %+v", one.name, got.Tone)
		}
		path, err := resolve(support, View{Kind: got.Kind, File: got.File})
		if err != nil {
			t.Errorf("%s cannot be shown: %v", one.name, err)
			continue
		}
		if copied, err := os.ReadFile(path); err != nil || string(copied) != one.data {
			t.Errorf("the copy of %s is not the same, %v", one.name, err)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("the copy of %s can be read by others: %v, %v", one.name, info.Mode(), err)
		}
	}
}

func TestAVideoIsCopiedAndItsToneRead(t *testing.T) {
	support := t.TempDir()
	got, err := Import(support, filepath.Join("testdata", "clip.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != Video || !strings.HasSuffix(got.File, ".mp4") || luminance(got.Light) <= luminance(got.Dark) || luminance(got.Light) > 0.3 {
		t.Errorf("the clip was kept as %+v; want a dark video", got)
	}

	// Half a video has no list of its frames, so nothing can play it.
	whole, err := os.ReadFile(filepath.Join("testdata", "clip.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	half := write(t, filepath.Join(t.TempDir(), "half.mp4"), string(whole[:len(whole)/2]))
	if got, err := Import(support, half); err == nil {
		t.Errorf("half a video was kept as %+v", got)
	}
	if left := names(t, filepath.Join(support, folder)); len(left) != 1 {
		t.Errorf("the folder holds %v; want only the clip that plays", left)
	}
}

// A small file can hold a picture that would fill the Mac's memory.
func TestAPictureThatUnpacksTooLargeIsRefused(t *testing.T) {
	// 12000 by 12000 pixels, each a single bit that is black.
	const side = 12_000
	header := make([]byte, 13)
	binary.BigEndian.PutUint32(header[0:], side)
	binary.BigEndian.PutUint32(header[4:], side)
	header[8] = 1
	var rows, file bytes.Buffer
	packed := zlib.NewWriter(&rows)
	if _, err := packed.Write(make([]byte, (side/8+1)*side)); err != nil {
		t.Fatal(err)
	}
	if err := packed.Close(); err != nil {
		t.Fatal(err)
	}
	file.WriteString("\x89PNG\r\n\x1a\n")
	for _, chunk := range []struct {
		name string
		data []byte
	}{{"IHDR", header}, {"IDAT", rows.Bytes()}, {"IEND", nil}} {
		body := append([]byte(chunk.name), chunk.data...)
		file.Write(binary.BigEndian.AppendUint32(nil, uint32(len(chunk.data))))
		file.Write(body)
		file.Write(binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE(body)))
	}
	support := t.TempDir()
	_, err := Import(support, write(t, filepath.Join(t.TempDir(), "bomb.png"), file.String()))
	if err == nil || !strings.Contains(err.Error(), "too many pixels") {
		t.Errorf("the picture was answered with %v", err)
	}
	if left := names(t, filepath.Join(support, folder)); len(left) != 0 {
		t.Errorf("it left %v behind", left)
	}
}
