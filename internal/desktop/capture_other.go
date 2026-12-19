//go:build !darwin || !cgo

package desktop

import (
	"context"
	"errors"
)

func canCaptureScreen() bool {
	return false
}

func captureScreenRegion(_ context.Context) (CaptureResult, error) {
	return CaptureResult{}, errors.New("Screenshot capture is available on macOS only.")
}

func readClipboardImage(_ context.Context) (CaptureResult, error) {
	return CaptureResult{Canceled: true}, nil
}

func convertImageToPNG(_ []byte) ([]byte, bool) {
	return nil, false
}
