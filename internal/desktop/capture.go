package desktop

import (
	"context"

	"github.com/AMohamed0/relay/internal/chat"
)

// CaptureResult is an image captured from the screen. Canceled is true when
// the person dismissed capture with Escape.
type CaptureResult struct {
	Attachment *chat.Attachment `json:"attachment,omitempty"`
	Canceled   bool             `json:"canceled,omitempty"`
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
// resulting attachment without ever sending it automatically.
func (c *Chats) CaptureScreenshot(ctx context.Context, box MessageBox) (CaptureResult, error) {
	if c.Backend.Capture != nil {
		return c.Backend.Capture(ctx)
	}
	return captureScreenRegion(ctx, func(path string) (chat.Attachment, error) {
		return c.Backend.attach(ctx, "", box.left(), path)
	})
}
