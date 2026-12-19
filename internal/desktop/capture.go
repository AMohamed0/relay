package desktop

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
)

// CaptureResult is an image captured from the screen or read from the macOS
// clipboard. Canceled is true when the person dismissed capture with Escape or
// the clipboard holds no image.
type CaptureResult struct {
	Attachment *chat.Attachment `json:"attachment,omitempty"`
	Canceled   bool             `json:"canceled,omitempty"`
}

// DroppedFiles carries files or images dropped onto the window from Finder or
// macOS's floating screenshot thumbnail, with the drop position in window pixels.
type DroppedFiles struct {
	X           int               `json:"x"`
	Y           int               `json:"y"`
	Attachments []chat.Attachment `json:"attachments,omitempty"`
	Problem     string            `json:"problem,omitempty"`
}

// CanCapture reports whether interactive region screenshot capture is available
// on this platform.
func (c *Chats) CanCapture() bool {
	if c.Backend.Capture != nil {
		return true
	}
	return canCaptureScreen()
}

// CaptureScreenshot runs macOS interactive region capture and returns the
// resulting PNG attachment without ever sending it automatically.
func (c *Chats) CaptureScreenshot(ctx context.Context) (CaptureResult, error) {
	if c.Backend.Capture != nil {
		return c.Backend.Capture(ctx)
	}
	return captureScreenRegion(ctx)
}

// ClipboardImage reads an image from the native clipboard when the webview's
// paste event does not expose it directly. Clipboard contents are never logged.
func (c *Chats) ClipboardImage(ctx context.Context) (CaptureResult, error) {
	if c.Backend.Clipboard != nil {
		return c.Backend.Clipboard(ctx)
	}
	return readClipboardImage(ctx)
}

// AttachmentFromBytes validates and base64-encodes raw file bytes into a chat
// attachment, enforcing the shared 6 MiB limit and supported MIME types.
func AttachmentFromBytes(name, mediaType string, raw []byte) (chat.Attachment, error) {
	name = strings.TrimSpace(filepath.Base(name))
	if name == "" || name == "." || name == "/" {
		name = defaultAttachmentName(mediaType)
	}
	if mediaType == "" {
		mediaType = mediaTypeFromName(name)
	}
	kind := attachmentKindForMedia(mediaType)
	if kind == "" {
		return chat.Attachment{}, fmt.Errorf("%s is not a supported attachment type.", name)
	}
	if len(raw) == 0 {
		return chat.Attachment{}, fmt.Errorf("%s is empty.", name)
	}
	if len(raw) > chat.MaxDraftBytes {
		return chat.Attachment{}, errors.New("Attachments are limited to 6 MB per message.")
	}
	return chat.Attachment{
		Kind:      kind,
		Name:      name,
		MediaType: mediaType,
		Data:      base64.StdEncoding.EncodeToString(raw),
	}, nil
}

// AttachmentFromFile reads a local file (such as a dropped file or materialized
// macOS screenshot promise) into a chat attachment, converting TIFF/BMP images
// to PNG when supported on the host platform.
func AttachmentFromFile(path string) (chat.Attachment, error) {
	info, err := os.Stat(path)
	if err != nil {
		return chat.Attachment{}, errors.New("Relay could not read that file.")
	}
	if info.IsDir() {
		return chat.Attachment{}, errors.New("Drop a file rather than a folder.")
	}
	name := filepath.Base(path)
	mediaType := mediaTypeFromName(name)
	// Allow slightly larger raw TIFF/BMP files before PNG conversion, then
	// enforce the exact 6 MiB limit on the encoded attachment bytes.
	limit := int64(chat.MaxDraftBytes)
	if mediaType == "image/tiff" || mediaType == "image/bmp" {
		limit = 24 << 20
	}
	if info.Size() > limit {
		return chat.Attachment{}, errors.New("Attachments are limited to 6 MB per message.")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return chat.Attachment{}, errors.New("Relay could not read that file.")
	}
	if mediaType == "" {
		mediaType = sniffImageMedia(raw)
	}
	if mediaType == "image/tiff" || mediaType == "image/bmp" {
		if png, ok := convertImageToPNG(raw); ok {
			raw = png
			mediaType = "image/png"
			ext := filepath.Ext(name)
			if ext != "" {
				name = strings.TrimSuffix(name, ext) + ".png"
			} else {
				name = defaultAttachmentName(mediaType)
			}
		}
	}
	return AttachmentFromBytes(name, mediaType, raw)
}

func defaultAttachmentName(mediaType string) string {
	stamp := time.Now().Format("20060102-150405")
	switch mediaType {
	case "image/png":
		return "screenshot-" + stamp + ".png"
	case "image/jpeg":
		return "image-" + stamp + ".jpg"
	case "image/gif":
		return "image-" + stamp + ".gif"
	case "image/webp":
		return "image-" + stamp + ".webp"
	default:
		return "attachment-" + stamp
	}
}

func mediaTypeFromName(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	case ".tif", ".tiff":
		return "image/tiff"
	case ".svg":
		return "image/svg+xml"
	case ".pdf":
		return "application/pdf"
	case ".txt", ".md", ".log", ".csv", ".json", ".yaml", ".yml":
		return "text/plain"
	case ".wav":
		return "audio/wav"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".ogg":
		return "audio/ogg"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".mkv":
		return "video/x-matroska"
	default:
		return ""
	}
}

func sniffImageMedia(raw []byte) string {
	switch {
	case len(raw) >= 8 && string(raw[:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png"
	case len(raw) >= 3 && raw[0] == 0xff && raw[1] == 0xd8 && raw[2] == 0xff:
		return "image/jpeg"
	case len(raw) >= 6 && (string(raw[:6]) == "GIF87a" || string(raw[:6]) == "GIF89a"):
		return "image/gif"
	case len(raw) >= 12 && string(raw[:4]) == "RIFF" && string(raw[8:12]) == "WEBP":
		return "image/webp"
	case len(raw) >= 4 && ((raw[0] == 'I' && raw[1] == 'I' && raw[2] == 0x2a && raw[3] == 0x00) || (raw[0] == 'M' && raw[1] == 'M' && raw[2] == 0x00 && raw[3] == 0x2a)):
		return "image/tiff"
	case len(raw) >= 2 && raw[0] == 'B' && raw[1] == 'M':
		return "image/bmp"
	default:
		return ""
	}
}

func attachmentKindForMedia(mediaType string) string {
	switch mediaType {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/tiff", "image/svg+xml":
		return "image"
	case "application/pdf", "text/plain":
		return "file"
	case "audio/wav", "audio/x-wav", "audio/mpeg", "audio/mp4", "audio/ogg", "audio/webm":
		return "audio"
	case "video/mp4", "video/webm", "video/quicktime", "video/x-matroska":
		return "video"
	default:
		return ""
	}
}
