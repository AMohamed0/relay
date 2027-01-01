package desktop

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	_ "image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
)

// box is a backend with a trusted workspace, and the message box in it.
func box(t *testing.T) (*Chats, MessageBox, string) {
	t.Helper()
	store, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	folder := t.TempDir()
	if err := store.CreateWorkspace(t.Context(), storage.Workspace{ID: "w1", Name: "app", Path: folder, Created: time.Now(), Trusted: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.TrustWorkspace(t.Context(), "w1", time.Now()); err != nil {
		t.Fatal(err)
	}
	b := &Backend{Store: store, Launcher: &session.Launcher{Support: t.TempDir()}, Emit: func(string, any) {}}
	return &Chats{Backend: b}, MessageBox{Workspace: "w1"}, folder
}

func put(t *testing.T, dir, name string, raw []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// noise is a picture that compresses badly.
func noise(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = byte(rand.IntN(256))
	}
	return img
}

func TestEveryKindOfFileIsAttached(t *testing.T) {
	chats, at, _ := box(t)
	from := t.TempDir()
	var small bytes.Buffer
	if err := png.Encode(&small, image.NewGray(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	utf16 := []byte{0xff, 0xfe, 'h', 0, 'i', 0}
	for _, one := range []struct {
		name, kind, media string
		raw               []byte
	}{
		{"shot.png", "image", "image/png", small.Bytes()},
		{"clipping", "image", "image/png", small.Bytes()},
		{"plan.pdf", "file", "application/pdf", []byte("%PDF-1.7")},
		{"notes.md", "file", "text/plain", []byte("# Notes")},
		{"App.tsx", "file", "text/plain", []byte("export {}")},
		{"server.ts", "file", "text/plain", []byte("export {}")},
		{"main.py", "file", "text/plain", []byte("print(1)")},
		{"main.go", "file", "text/plain", []byte("package main")},
		{"config.json", "file", "text/plain", []byte("{}")},
		{"page.html", "file", "text/plain", []byte("<p>")},
		{"logo.svg", "file", "text/plain", []byte("<svg/>")},
		{"Makefile", "file", "text/plain", []byte("all:")},
		{"windows.csv", "file", "text/plain", utf16},
		{"clip.mov", "video", "video/quicktime", []byte("movie")},
		{"brief.docx", "copy", "", []byte("PK\x03\x04\x00")},
		{"app.zip", "copy", "", []byte("PK\x03\x04\x00")},
		{"long.log", "copy", "", bytes.Repeat([]byte("line\n"), maxInlineText)},
		{"broken.heic", "copy", "", []byte("no picture")},
	} {
		got := chats.Backend.attachAll(t.Context(), at, []string{put(t, from, one.name, one.raw)})
		if got.Problem != "" || len(got.Attachments) != 1 {
			t.Errorf("%s: %+v", one.name, got)
			continue
		}
		a := got.Attachments[0]
		if a.Kind != one.kind || a.MediaType != one.media || a.Name != one.name {
			t.Errorf("%s was attached as %s %s %s", one.name, a.Kind, a.MediaType, a.Name)
		}
		if err := (chat.Draft{Attachments: got.Attachments}).Validate(); err != nil {
			t.Errorf("%s: %v", one.name, err)
		}
		if a.Kind == "copy" {
			if kept, err := os.ReadFile(a.Path); err != nil || !bytes.Equal(kept, one.raw) || filepath.Base(a.Path) != one.name {
				t.Errorf("the copy of %s is at %s: %v", one.name, a.Path, err)
			}
		}
		if one.name == "windows.csv" {
			if text, _ := base64.StdEncoding.DecodeString(a.Data); string(text) != "hi" {
				t.Errorf("UTF-16 text was attached as %q", text)
			}
		}
	}
}

func TestLargePicturesAreMadeSmaller(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("pictures are converted by macOS")
	}
	chats, at, _ := box(t)
	from := t.TempDir()
	var large, wide bytes.Buffer
	if err := errors.Join(
		png.Encode(&large, noise(1600, 1200)),
		png.Encode(&wide, image.NewGray(image.Rect(0, 0, 9000, 20))),
	); err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{"large.png": large.Bytes(), "wide.png": wide.Bytes()} {
		got := chats.Backend.attachAll(t.Context(), at, []string{put(t, from, name, raw)})
		if got.Problem != "" || len(got.Attachments) != 1 || got.Attachments[0].Kind != "image" {
			t.Fatalf("%s: %+v", name, got.Problem)
		}
		data, _ := base64.StdEncoding.DecodeString(got.Attachments[0].Data)
		shrunk, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || len(data) > maxPicture || shrunk.Width > maxPictureSide {
			t.Errorf("%s became %d bytes, %d wide: %v", name, len(data), shrunk.Width, err)
		}
	}
}

func TestAPhonePhotoBecomesJPEG(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("pictures are converted by macOS")
	}
	chats, at, _ := box(t)
	from := t.TempDir()
	var shot bytes.Buffer
	if err := png.Encode(&shot, image.NewGray(image.Rect(0, 0, 400, 300))); err != nil {
		t.Fatal(err)
	}
	photo := filepath.Join(from, "photo.HEIC")
	if out, err := exec.Command("/usr/bin/sips", "-s", "format", "heic", put(t, from, "shot.png", shot.Bytes()), "--out", photo).CombinedOutput(); err != nil {
		t.Fatalf("sips: %v: %s", err, out)
	}
	got := chats.Backend.attachAll(t.Context(), at, []string{photo})
	if len(got.Attachments) != 1 || got.Attachments[0].Name != "photo.jpg" || got.Attachments[0].MediaType != "image/jpeg" {
		t.Fatalf("attached %+v", got)
	}
	data, _ := base64.StdEncoding.DecodeString(got.Attachments[0].Data)
	if size, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || size.Width != 400 {
		t.Errorf("the photo is %+v: %v", size, err)
	}
}

func TestFilesOfTheWorkspaceGoByTheirPath(t *testing.T) {
	chats, at, folder := box(t)
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(folder, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	code := put(t, filepath.Join(folder, "src"), "App.tsx", []byte("export {}"))
	secret := put(t, outside, "key.bin", []byte{0, 1})
	link := filepath.Join(folder, "link.bin")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	got := chats.Backend.attachAll(t.Context(), at, []string{code, filepath.Join(folder, "src"), link, outside})
	if len(got.Attachments) != 3 || !strings.Contains(got.Problem, "folder outside this workspace") {
		t.Fatalf("%+v", got)
	}
	for i, want := range []string{"src/App.tsx", "src"} {
		if a := got.Attachments[i]; a.Kind != "mention" || a.Path != want {
			t.Errorf("attached %+v, want a mention of %s", a, want)
		}
	}
	// A link that leads out of the workspace is not a file of it.
	if a := got.Attachments[2]; a.Kind != "copy" {
		t.Errorf("a link out of the workspace was attached as %+v", a)
	}
}

func TestOneBadFileLeavesTheOthers(t *testing.T) {
	chats, at, _ := box(t)
	from := t.TempDir()
	paths := []string{put(t, from, "empty.txt", nil), filepath.Join(from, "gone.txt")}
	for i := range chat.MaxInputs + 2 {
		paths = append(paths, put(t, from, string(rune('a'+i))+".txt", []byte("x")))
	}
	got := chats.Backend.attachAll(t.Context(), at, paths)
	if len(got.Attachments) != chat.MaxInputs {
		t.Fatalf("%d files were attached", len(got.Attachments))
	}
	for _, want := range []string{"empty.txt is empty.", "could not read gone.txt", "so 2 were left out"} {
		if !strings.Contains(got.Problem, want) {
			t.Errorf("%q does not say %q", got.Problem, want)
		}
	}
	// What no longer fits inside the message becomes a copy.
	at.Bytes = chat.MaxDraftBytes
	if got := chats.Backend.attachAll(t.Context(), at, paths[2:3]); len(got.Attachments) != 1 || got.Attachments[0].Kind != "copy" {
		t.Errorf("in a full message: %+v", got)
	}
}

func TestCopiesMoveToTheSessionAndGoWithIt(t *testing.T) {
	chats, at, _ := box(t)
	b := chats.Backend
	now := time.Now()
	for _, id := range []string{"s1", "s2"} {
		if err := b.Store.CreateSession(t.Context(), storage.Session{ID: id, Workspace: "w1", Provider: "codex", Title: id, Created: now}); err != nil {
			t.Fatal(err)
		}
	}
	docx := put(t, t.TempDir(), "brief.docx", []byte("PK\x00"))
	files := b.attachAll(t.Context(), at, []string{docx, docx}).Attachments
	files = append(files, chat.Attachment{Kind: "file", Name: "plan.pdf", MediaType: "application/pdf", Data: "JVBERg=="},
		chat.Attachment{Kind: "file", Name: "a.ts", MediaType: "text/plain", Data: "YQ=="})
	made, err := b.keep("s1", "codex", files)
	if err != nil || len(made) != 3 {
		t.Fatalf("keep = %v, %v", made, err)
	}
	home := filepath.Join(b.copies(), "s1")
	for i, want := range []string{"brief.docx", "brief-2.docx", "plan.pdf"} {
		if files[i].Kind != "copy" || files[i].Path != filepath.Join(home, want) {
			t.Errorf("attachment %d is %+v", i, files[i])
		}
	}
	if files[3].Kind != "file" {
		t.Errorf("text Codex takes became %+v", files[3])
	}
	// One taken back from the queue is where it belongs already.
	if made, err := b.keep("s1", "codex", files[:1]); err != nil || len(made) != 0 {
		t.Errorf("keeping it again = %v, %v", made, err)
	}
	// A path of the page's own choosing is not a copy.
	for _, path := range []string{docx, filepath.Join(b.copies(), "..", "relay.db"), files[0].Path} {
		if _, err := b.keep("s2", "codex", []chat.Attachment{{Kind: "copy", Name: "x", Path: path}}); err == nil {
			t.Errorf("%s was taken for a copy of s2's", path)
		}
	}
	if err := b.SweepCopies(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "plan.pdf")); err != nil {
		t.Errorf("a running session lost its copy: %v", err)
	}
	if _, err := os.Stat(filepath.Join(b.copies(), draftCopies)); !os.IsNotExist(err) {
		t.Errorf("copies of messages never sent are still there: %v", err)
	}
	if err := b.Store.EndSession(t.Context(), "s1", now.Add(-keepCopies-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := b.SweepCopies(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Errorf("a session that ended long ago still has copies: %v", err)
	}
}

func TestADropIsTakenOnce(t *testing.T) {
	chats, at, _ := box(t)
	var told DroppedFiles
	chats.Backend.Emit = func(_ string, data any) { told = data.(DroppedFiles) }
	temporary := t.TempDir()
	dir := filepath.Join(temporary, "promised")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	chats.Backend.Drop(3, 4, []string{put(t, dir, "a.ts", []byte("a"))}, dir)
	if got := chats.TakeDrop(t.Context(), at, told.Drop); len(got.Attachments) != 1 || told.X != 3 {
		t.Fatalf("TakeDrop = %+v of %+v", got, told)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("the folder of a taken drop is still there")
	}
	if got := chats.TakeDrop(t.Context(), at, told.Drop); len(got.Attachments) != 0 || got.Problem == "" {
		t.Errorf("a drop was taken twice: %+v", got)
	}
}

func TestBytesPasteAndScreenshot(t *testing.T) {
	chats, at, _ := box(t)
	got, err := chats.AttachBytes(t.Context(), at, "../../a\n.ts", base64.StdEncoding.EncodeToString([]byte("a")))
	if err != nil || len(got.Attachments) != 1 || strings.ContainsAny(got.Attachments[0].Name, "/\n") {
		t.Errorf("AttachBytes = %+v, %v", got, err)
	}
	file := put(t, t.TempDir(), "a.py", []byte("a"))
	chats.Backend.Clipboard = func() ([]string, string, error) { return []string{file}, "", nil }
	if got, err := chats.PasteFiles(t.Context(), at); err != nil || len(got.Attachments) != 1 {
		t.Errorf("PasteFiles = %+v, %v", got, err)
	}
	chats.Backend.Clipboard = func() ([]string, string, error) { return nil, "", nil }
	if got, err := chats.PasteFiles(t.Context(), at); err != nil || len(got.Attachments) != 0 || got.Problem != "" {
		t.Errorf("an empty clipboard gave %+v, %v", got, err)
	}
	want := &chat.Attachment{Kind: "image", Name: "shot.png", MediaType: "image/png", Data: "iVBORw0KGgo="}
	chats.Backend.Capture = func(context.Context) (CaptureResult, error) { return CaptureResult{Attachment: want}, nil }
	if !chats.CanCapture() {
		t.Fatal("expected CanCapture true when Capture hook is set")
	}
	if shot, err := chats.CaptureScreenshot(t.Context(), at); err != nil || shot.Attachment != want {
		t.Errorf("CaptureScreenshot = %+v, %v", shot, err)
	}
	chats.Backend.Capture = func(context.Context) (CaptureResult, error) {
		return CaptureResult{}, errors.New("Screen Recording access was denied.")
	}
	if _, err := chats.CaptureScreenshot(t.Context(), at); err == nil {
		t.Error("a refused screenshot gave no error")
	}
}

func TestADocumentIsAttachedAsMarkdown(t *testing.T) {
	chats, at, folder := box(t)
	docx := func(text string) []byte {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for name, said := range map[string]string{
			"_rels/.rels":       `<Relationships><Relationship Type="x/officeDocument" Target="word/document.xml"/></Relationships>`,
			"word/document.xml": `<document><body><p><r><t>` + text + `</t></r></p></body></document>`,
		} {
			w, err := z.Create(name)
			if err == nil {
				_, err = w.Write([]byte(said))
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	from := t.TempDir()
	inside := filepath.Join(folder, "docs")
	if err := os.Mkdir(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("word ", maxInlineText/4)
	got := chats.Backend.attachAll(t.Context(), at, []string{
		put(t, from, "brief.docx", docx("Ship it.")),
		put(t, inside, "plan.docx", docx("Plan.")),
		put(t, from, "long.docx", docx(long)),
	})
	if got.Problem != "" || len(got.Attachments) != 3 {
		t.Fatalf("%+v", got)
	}
	for i, want := range []string{"Converted from brief.docx, without its pictures.\n\nShip it.\n", "Converted from docs/plan.docx, without its pictures.\n\nPlan.\n"} {
		a := got.Attachments[i]
		text, err := base64.StdEncoding.DecodeString(a.Data)
		if err != nil || a.Kind != "file" || a.Name != []string{"brief.md", "plan.md"}[i] || string(text) != want {
			t.Errorf("attached %s %s: %q", a.Kind, a.Name, text)
		}
	}
	// One too long for a message is a file the agent reads in parts.
	a := got.Attachments[2]
	if text, err := os.ReadFile(a.Path); err != nil || a.Kind != "copy" || filepath.Base(a.Path) != "long.md" || !strings.Contains(string(text), strings.TrimSpace(long)) {
		t.Errorf("the long one is a %s at %s: %v", a.Kind, a.Path, err)
	}
}
