package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/document"
	"github.com/AMohamed0/relay/internal/providers/antigravity"
	"github.com/AMohamed0/relay/internal/providers/claude"
	"github.com/AMohamed0/relay/internal/providers/codex"
)

const (
	// maxPicture and maxPictureSide are the largest picture a model takes.
	// A larger one is made smaller first.
	maxPicture     = 3_700_000
	maxPictureSide = 8000
	// maxInline is the largest PDF, sound or video that goes inside the message.
	maxInline = 4 << 20
	// maxInlineText is the longest text that goes inside the message. The
	// agent reads a longer one in parts, so that it does not fill its memory.
	maxInlineText = 256 << 10
	// maxCopy is the largest file Relay keeps a copy of.
	maxCopy = 1 << 30
	// keepCopies is how long copies outlive the end of their session, which
	// can be resumed until then and later.
	keepCopies = 30 * 24 * time.Hour
	// dropWaits is how long dropped files wait for the page to take them.
	dropWaits = time.Minute
	// draftCopies holds the copies that belong to no session yet.
	draftCopies = "drafts"
)

// MessageBox is the message box that files are attached to: whose it is, and
// how much it holds already.
type MessageBox struct {
	Workspace string `json:"workspace"`
	Session   string `json:"session"`
	Count     int    `json:"count"`
	Bytes     int    `json:"bytes"`
}

func (m MessageBox) left() int { return chat.MaxDraftBytes - m.Bytes }

// Attached is what came of the files a person chose, pasted or dropped. A
// file that could not be attached is explained in Problem, and the others stay.
type Attached struct {
	Attachments []chat.Attachment `json:"attachments,omitempty"`
	Problem     string            `json:"problem,omitempty"`
}

// DraggedFiles says where files are held over the window, in window pixels.
// Over is false once they have left it or were let go.
type DraggedFiles struct {
	X    int  `json:"x"`
	Y    int  `json:"y"`
	Over bool `json:"over"`
}

// DroppedFiles says where files were dropped on the window. The message box
// there takes them with TakeDrop.
type DroppedFiles struct {
	X    int `json:"x"`
	Y    int `json:"y"`
	Drop int `json:"drop"`
}

// drops holds what was dropped last, until a message box takes it.
type drops struct {
	mu      sync.Mutex
	id      int
	paths   []string
	cleanup string
}

// take hands over a drop once. The caller removes the cleanup folder.
func (d *drops) take(id int) (paths []string, cleanup string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if id != d.id {
		return nil, ""
	}
	paths, cleanup = d.paths, d.cleanup
	d.paths, d.cleanup = nil, ""
	return paths, cleanup
}

// Drop keeps files dropped on the window for the message box under them.
// cleanup is a folder to remove afterwards, or empty.
func (b *Backend) Drop(x, y int, paths []string, cleanup string) {
	b.drops.mu.Lock()
	old := b.drops.cleanup
	b.drops.id++
	id := b.drops.id
	b.drops.paths, b.drops.cleanup = paths, cleanup
	b.drops.mu.Unlock()
	discard(old)
	time.AfterFunc(dropWaits, func() {
		_, left := b.drops.take(id)
		discard(left)
	})
	b.Emit(FilesDropped, DroppedFiles{X: x, Y: y, Drop: id})
}

// PictureFile writes a picture that came without a file to one, in a folder
// that the caller removes.
func PictureFile(raw []byte, ext string) (path, dir string, err error) {
	dir, err = os.MkdirTemp("", "relay-picture-*")
	if err != nil {
		return "", "", errors.New("Relay could not prepare that picture.")
	}
	path = filepath.Join(dir, "image-"+time.Now().Format("20060102-150405")+ext)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return "", dir, errors.New("Relay could not prepare that picture.")
	}
	return path, dir, nil
}

func discard(dir string) {
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}

// TakeDrop attaches the files of a drop to the message box they fell on.
func (c *Chats) TakeDrop(ctx context.Context, box MessageBox, drop int) Attached {
	paths, cleanup := c.Backend.drops.take(drop)
	defer discard(cleanup)
	if len(paths) == 0 {
		return Attached{Problem: "Relay could not read what was dropped."}
	}
	return c.Backend.attachAll(ctx, box, paths)
}

// ChooseFiles opens the system's file dialog and attaches what was picked.
func (c *Chats) ChooseFiles(ctx context.Context, box MessageBox) (Attached, error) {
	if c.Backend.ChooseFiles == nil {
		return Attached{}, errors.New("no file dialog is available")
	}
	paths, err := c.Backend.ChooseFiles()
	if err != nil || len(paths) == 0 {
		return Attached{}, err
	}
	return c.Backend.attachAll(ctx, box, paths), nil
}

// PasteFiles attaches the files or the picture on the clipboard. It answers
// nothing when the clipboard holds neither. Its contents are never logged.
func (c *Chats) PasteFiles(ctx context.Context, box MessageBox) (Attached, error) {
	read := clipboardFiles
	if c.Backend.Clipboard != nil {
		read = c.Backend.Clipboard
	}
	paths, cleanup, err := read()
	defer discard(cleanup)
	if err != nil || len(paths) == 0 {
		return Attached{}, err
	}
	return c.Backend.attachAll(ctx, box, paths), nil
}

// AttachBytes attaches a file of which the page holds only the contents.
func (c *Chats) AttachBytes(ctx context.Context, box MessageBox, name, data string) (Attached, error) {
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return Attached{}, errors.New("Relay could not read that file.")
	}
	dir, err := os.MkdirTemp("", "relay-attach-*")
	if err != nil {
		return Attached{}, errors.New("Relay could not prepare that file.")
	}
	defer discard(dir)
	path := filepath.Join(dir, fileName(name))
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return Attached{}, errors.New("Relay could not prepare that file.")
	}
	return c.Backend.attachAll(ctx, box, []string{path}), nil
}

func (b *Backend) attachAll(ctx context.Context, box MessageBox, paths []string) Attached {
	var out Attached
	base, err := b.composerRoot(ctx, box.Workspace, box.Session)
	if err != nil {
		return Attached{Problem: sentence(err)}
	}
	var problems []string
	left := box.left()
	for i, path := range paths {
		if box.Count+len(out.Attachments) >= chat.MaxInputs {
			rest := len(paths) - i
			problems = append(problems, fmt.Sprintf("A message takes up to %d attachments, so %d %s left out.", chat.MaxInputs, rest, plural(rest, "was", "were")))
			break
		}
		one, err := b.attach(ctx, base, left, path)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		left -= base64.StdEncoding.DecodedLen(len(one.Data))
		out.Attachments = append(out.Attachments, one)
	}
	out.Problem = strings.Join(problems, " ")
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// attach turns a file of the person's into an attachment. No file is refused
// for its type. Pictures, PDFs, sound, video and text go inside the message
// when they fit in the bytes left of it, and a document such as one of Word's
// does as Markdown. Any other file of the workspace goes by its path, and for
// one from elsewhere Relay keeps a copy, which the agent opens with its own
// tools. base is the session's folder, or empty.
func (b *Backend) attach(ctx context.Context, base string, left int, path string) (chat.Attachment, error) {
	name := fileName(filepath.Base(path))
	info, err := os.Stat(path)
	if err != nil {
		return chat.Attachment{}, fmt.Errorf("Relay could not read %s.", name)
	}
	inside := within(base, path)
	if info.IsDir() {
		if inside == "" {
			return chat.Attachment{}, fmt.Errorf("%s is a folder outside this workspace. Attach the files you need from it, or a zip of it.", name)
		}
		return chat.Attachment{Kind: "mention", Name: inside, Path: inside}, nil
	}
	switch {
	case !info.Mode().IsRegular():
		return chat.Attachment{}, fmt.Errorf("%s is not a file.", name)
	case info.Size() == 0:
		return chat.Attachment{}, fmt.Errorf("%s is empty.", name)
	}
	fits := func(raw []byte, kind, mediaType string) (chat.Attachment, bool) {
		if len(raw) == 0 || len(raw) > left {
			return chat.Attachment{}, false
		}
		return chat.Attachment{Kind: kind, Name: name, MediaType: mediaType, Data: base64.StdEncoding.EncodeToString(raw)}, true
	}
	if document.Converts(name) {
		// One that cannot be converted, as with a password, goes as it is.
		if text, err := document.Markdown(ctx, path); err == nil {
			from := name
			if inside != "" {
				from = inside
			}
			name = strings.TrimSuffix(name, filepath.Ext(name)) + ".md"
			raw := []byte("Converted from " + from + ", without its pictures.\n\n" + text + "\n")
			if len(raw) <= maxInlineText {
				if one, ok := fits(raw, "file", "text/plain"); ok {
					return one, nil
				}
			}
			return b.draftCopy(name, func(to string) error { return os.WriteFile(to, raw, 0o600) })
		}
	}
	kind, mediaType := mediaOf(path)
	switch kind {
	case "image":
		raw, media := readPicture(path, mediaType, info.Size())
		if media != mediaType {
			name = strings.TrimSuffix(name, filepath.Ext(name)) + map[string]string{"image/png": ".png", "image/jpeg": ".jpg"}[media]
		}
		if one, ok := fits(raw, kind, media); ok {
			return one, nil
		}
		name = fileName(filepath.Base(path))
	case "file", "audio", "video":
		if info.Size() <= maxInline {
			if raw, err := os.ReadFile(path); err == nil {
				if one, ok := fits(raw, kind, mediaType); ok {
					return one, nil
				}
			}
		}
	}
	if inside != "" && !strings.ContainsAny(inside, "\"\\\r\n\x00") {
		return chat.Attachment{Kind: "mention", Name: inside, Path: inside}, nil
	}
	if kind == "" && info.Size() <= maxInlineText {
		if raw, err := os.ReadFile(path); err == nil {
			if one, ok := fits(plainText(raw), "file", "text/plain"); ok {
				return one, nil
			}
		}
	}
	if info.Size() > maxCopy {
		return chat.Attachment{}, fmt.Errorf("%s is over 1 GB. Write in your message where it is instead.", name)
	}
	return b.draftCopy(name, func(to string) error { return copyFile(path, to) })
}

// draftCopy keeps a copy of a file for a message that is not sent yet.
func (b *Backend) draftCopy(name string, put func(to string) error) (chat.Attachment, error) {
	kept, err := place(filepath.Join(b.copies(), draftCopies, rand.Text()), name, put)
	if err != nil {
		return chat.Attachment{}, fmt.Errorf("Relay could not copy %s.", name)
	}
	return chat.Attachment{Kind: "copy", Name: name, Path: kept}, nil
}

// within is the path of a file from base, or nothing when it is not in there.
func within(base, path string) string {
	if base == "" {
		return ""
	}
	root, err := filepath.EvalSymlinks(base)
	if err != nil {
		return ""
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	inside, err := filepath.Rel(root, real)
	if err != nil || inside == "." || !filepath.IsLocal(inside) {
		return ""
	}
	return inside
}

// fileName is a name that is safe to give a copy.
func fileName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '/' {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, ""))
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "attachment"
	}
	return name
}

// copies is the folder that holds Relay's copies of attached files: one
// folder for each session, and one for the messages not sent yet.
func (b *Backend) copies() string { return filepath.Join(b.Launcher.Support, "attachments") }

func copyFile(from, to string) error {
	if cloneFile(from, to) {
		return os.Chmod(to, 0o600)
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err = errors.Join(err, out.Close()); err != nil {
		_ = os.Remove(to)
	}
	return err
}

// place puts a file in a folder of Relay's own, under a name that is still
// free there.
func place(dir, name string, put func(to string) error) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 1; ; n++ {
		to := filepath.Join(dir, name)
		if n > 1 {
			to = filepath.Join(dir, stem+"-"+strconv.Itoa(n)+ext)
		}
		if _, err := os.Lstat(to); err == nil {
			continue
		}
		return to, put(to)
	}
}

// keep makes the attachments of a draft ready for a session's provider. A
// copy moves to the session's own folder, and what the provider does not take
// inside a message becomes one. made are the files that were put there.
func (b *Backend) keep(session, provider string, files []chat.Attachment) (made []string, err error) {
	if session != filepath.Base(session) || session == "" {
		return nil, errors.New("that session is not one of Relay's")
	}
	dir := filepath.Join(b.copies(), session)
	for i := range files {
		one := &files[i]
		var path string
		switch {
		case one.Kind == "copy":
			real, err := filepath.EvalSymlinks(one.Path)
			if err != nil {
				return made, fmt.Errorf("%s is no longer there. Attach it again.", one.Name)
			}
			if within(dir, real) != "" {
				one.Path = real
				continue
			}
			if within(filepath.Join(b.copies(), draftCopies), real) == "" {
				return made, errors.New("attach that file again")
			}
			path, err = place(dir, fileName(one.Name), func(to string) error { return os.Link(real, to) })
			if err != nil {
				return made, fmt.Errorf("Relay could not copy %s.", one.Name)
			}
		case one.Data != "" && !takes(provider, one.MediaType):
			raw, err := base64.StdEncoding.DecodeString(one.Data)
			if err != nil {
				return made, errors.New("the attachment is unreadable")
			}
			path, err = place(dir, fileName(one.Name), func(to string) error { return os.WriteFile(to, raw, 0o600) })
			if err != nil {
				return made, fmt.Errorf("Relay could not copy %s.", one.Name)
			}
		default:
			continue
		}
		made = append(made, path)
		*one = chat.Attachment{Kind: "copy", Name: one.Name, Path: path}
	}
	return made, nil
}

func removeAll(paths []string) error {
	var err error
	for _, path := range paths {
		err = errors.Join(err, os.Remove(path))
	}
	return err
}

// takes reports whether a provider takes contents of this type inside a message.
func takes(provider, mediaType string) bool {
	family, _, _ := strings.Cut(mediaType, "/")
	switch provider {
	case claude.Provider:
		return family == "image" || family == "text" || mediaType == "application/pdf"
	case codex.Provider:
		return family == "image" || family == "text" || family == "audio"
	case antigravity.Provider:
		return true
	}
	return false
}

// SweepCopies removes the copies nobody needs any more: those of messages
// that were never sent, and those of sessions that ended a while ago.
func (b *Backend) SweepCopies(ctx context.Context) error {
	entries, err := os.ReadDir(b.copies())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	sessions, err := b.Store.Sessions(ctx)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, s := range sessions {
		keep[s.ID] = s.Ended.IsZero() || time.Since(s.Ended) < keepCopies
	}
	for _, entry := range entries {
		if !keep[entry.Name()] {
			err = errors.Join(err, os.RemoveAll(filepath.Join(b.copies(), entry.Name())))
		}
	}
	return err
}

// readPicture reads a picture the way a model takes it. One that is too large, or
// of a kind models do not know, is converted. It answers nothing for one that
// cannot be read, and mediaType says what it now is.
func readPicture(path, mediaType string, size int64) ([]byte, string) {
	known := mediaType == "image/png" || mediaType == "image/jpeg" || mediaType == "image/gif" || mediaType == "image/webp"
	if known && size <= maxPicture && pictureSide(path) <= maxPictureSide {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, mediaType
		}
		return raw, mediaType
	}
	// A screenshot stays sharp as PNG. A photo is many times smaller as JPEG.
	raw, png := shrinkPicture(path, maxPicture, maxPictureSide, mediaType != "image/heic" && mediaType != "image/jpeg")
	switch {
	case len(raw) == 0:
		return nil, mediaType
	case png:
		return raw, "image/png"
	}
	return raw, "image/jpeg"
}

// plainText is a file's contents as text, or nothing when it is not text.
func plainText(raw []byte) []byte {
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(raw, []byte{0xff, 0xfe}):
		order = binary.LittleEndian
	case bytes.HasPrefix(raw, []byte{0xfe, 0xff}):
		order = binary.BigEndian
	}
	if order != nil && len(raw)%2 == 0 {
		units := make([]uint16, 0, len(raw)/2)
		for i := 2; i < len(raw); i += 2 {
			units = append(units, order.Uint16(raw[i:]))
		}
		raw = []byte(string(utf16.Decode(units)))
	}
	raw = bytes.TrimPrefix(raw, []byte("\ufeff"))
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return nil
	}
	return raw
}

// mediaOf says what a file is when it is a picture, a PDF, sound or video. It
// answers nothing for any other, text among them.
func mediaOf(path string) (kind, mediaType string) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image", "image/png"
	case ".jpg", ".jpeg":
		return "image", "image/jpeg"
	case ".gif":
		return "image", "image/gif"
	case ".webp":
		return "image", "image/webp"
	case ".bmp":
		return "image", "image/bmp"
	case ".tif", ".tiff":
		return "image", "image/tiff"
	case ".heic", ".heif":
		return "image", "image/heic"
	case ".pdf":
		return "file", "application/pdf"
	case ".wav":
		return "audio", "audio/wav"
	case ".mp3":
		return "audio", "audio/mpeg"
	case ".m4a":
		return "audio", "audio/mp4"
	case ".ogg":
		return "audio", "audio/ogg"
	case ".mp4":
		return "video", "video/mp4"
	case ".webm":
		return "video", "video/webm"
	case ".mov":
		return "video", "video/quicktime"
	case ".mkv":
		return "video", "video/x-matroska"
	case "":
		if media := sniffed(path); media != "" {
			return "image", media
		}
	}
	return "", ""
}

// sniffed tells a picture by how it begins, for a file with no extension.
func sniffed(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	raw := make([]byte, 12)
	n, _ := io.ReadFull(file, raw)
	raw = raw[:n]
	switch {
	case bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(raw, []byte{0xff, 0xd8, 0xff}):
		return "image/jpeg"
	case bytes.HasPrefix(raw, []byte("GIF87a")), bytes.HasPrefix(raw, []byte("GIF89a")):
		return "image/gif"
	case len(raw) == 12 && string(raw[:4]) == "RIFF" && string(raw[8:]) == "WEBP":
		return "image/webp"
	}
	return ""
}
