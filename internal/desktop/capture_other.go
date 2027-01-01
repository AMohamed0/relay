//go:build !darwin || !cgo

package desktop

import (
	"context"
	"errors"

	"github.com/AMohamed0/relay/internal/chat"
)

func canCaptureScreen() bool {
	return false
}

func captureScreenRegion(context.Context, func(path string) (chat.Attachment, error)) (CaptureResult, error) {
	return CaptureResult{}, errors.New("Screenshot capture is available on macOS only.")
}

func clipboardFiles() (paths []string, cleanup string, err error) { return nil, "", nil }

func pictureSide(string) int { return 0 }

func shrinkPicture(string, int, int, bool) (raw []byte, png bool) { return nil, false }

func cloneFile(string, string) bool { return false }
