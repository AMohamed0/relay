package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
)

func TestAttachmentFromBytesValidationAndLimits(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	att, err := AttachmentFromBytes("", "image/png", png)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if att.Kind != "image" || att.MediaType != "image/png" || !strings.HasSuffix(att.Name, ".png") {
		t.Fatalf("unexpected attachment: %+v", att)
	}
	decoded, err := base64.StdEncoding.DecodeString(att.Data)
	if err != nil || !bytes.Equal(decoded, png) {
		t.Fatalf("decoded image bytes mismatch")
	}

	// Oversized input must be rejected with a clear message and never substitute a path.
	huge := make([]byte, chat.MaxDraftBytes+1)
	if _, err := AttachmentFromBytes("big.png", "image/png", huge); err == nil || !strings.Contains(err.Error(), "6 MB") {
		t.Fatalf("expected 6 MB limit error, got %v", err)
	}

	// Unsupported MIME type must be rejected.
	if _, err := AttachmentFromBytes("archive.zip", "application/zip", []byte("PK")); err == nil {
		t.Fatal("expected unsupported type error")
	}
}

func TestAttachmentFromFile(t *testing.T) {
	dir := t.TempDir()
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	path := filepath.Join(dir, "clip.png")
	if err := os.WriteFile(path, png, 0o600); err != nil {
		t.Fatal(err)
	}
	att, err := AttachmentFromFile(path)
	if err != nil {
		t.Fatalf("AttachmentFromFile: %v", err)
	}
	if att.Path != "" {
		t.Fatalf("image attachment must carry bytes, never a file path: %q", att.Path)
	}
	decoded, err := base64.StdEncoding.DecodeString(att.Data)
	if err != nil || !bytes.Equal(decoded, png) {
		t.Fatalf("file bytes mismatch")
	}
	if _, err := AttachmentFromFile(dir); err == nil {
		t.Fatal("expected directory drop error")
	}
}

func TestCaptureScreenshotAndClipboardHooks(t *testing.T) {
	want := &chat.Attachment{Kind: "image", Name: "shot.png", MediaType: "image/png", Data: "iVBORw0KGgo="}
	chats := &Chats{Backend: &Backend{
		Capture: func(context.Context) (CaptureResult, error) {
			return CaptureResult{Attachment: want}, nil
		},
		Clipboard: func(context.Context) (CaptureResult, error) {
			return CaptureResult{Canceled: true}, nil
		},
	}}
	if !chats.CanCapture() {
		t.Fatal("expected CanCapture true when Capture hook is set")
	}
	got, err := chats.CaptureScreenshot(context.Background())
	if err != nil || got.Canceled || got.Attachment == nil || got.Attachment.Data != want.Data {
		t.Fatalf("CaptureScreenshot = %+v, %v", got, err)
	}
	clip, err := chats.ClipboardImage(context.Background())
	if err != nil || !clip.Canceled || clip.Attachment != nil {
		t.Fatalf("ClipboardImage = %+v, %v", clip, err)
	}

	// Denied access surfaces a clear error.
	chats.Backend.Capture = func(context.Context) (CaptureResult, error) {
		return CaptureResult{}, errors.New("Screen Recording access was denied.")
	}
	if _, err := chats.CaptureScreenshot(context.Background()); err == nil || !strings.Contains(err.Error(), "Screen Recording") {
		t.Fatalf("expected denied error, got %v", err)
	}
}
