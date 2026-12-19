//go:build darwin && cgo

package app

import "C"

import (
	"os"
	"strings"
	"sync"
	"unsafe"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/desktop"
)

var (
	dropSinkMu sync.RWMutex
	dropSink   func(desktop.DroppedFiles)
)

func setDropSink(fn func(desktop.DroppedFiles)) {
	dropSinkMu.Lock()
	dropSink = fn
	dropSinkMu.Unlock()
}

func emitDropped(payload desktop.DroppedFiles) {
	dropSinkMu.RLock()
	fn := dropSink
	dropSinkMu.RUnlock()
	if fn != nil {
		fn(payload)
	}
}

//export relayDropPathsCallback
func relayDropPathsCallback(x C.int, y C.int, joinedPaths *C.char, cleanupDir *C.char) {
	var pathsRaw, dir string
	if joinedPaths != nil {
		pathsRaw = C.GoString(joinedPaths)
	}
	if cleanupDir != nil {
		dir = C.GoString(cleanupDir)
	}
	if dir != "" {
		defer os.RemoveAll(dir)
	}
	var attachments []chat.Attachment
	var problem string
	for _, path := range strings.Split(pathsRaw, "\n") {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		att, err := desktop.AttachmentFromFile(path)
		if err != nil {
			if problem == "" {
				problem = err.Error()
			}
			continue
		}
		attachments = append(attachments, att)
	}
	if len(attachments) == 0 && problem == "" {
		problem = "Relay could not read the dropped file."
	}
	emitDropped(desktop.DroppedFiles{
		X:           int(x),
		Y:           int(y),
		Attachments: attachments,
		Problem:     problem,
	})
}

//export relayDropImageCallback
func relayDropImageCallback(x C.int, y C.int, bytes unsafe.Pointer, length C.size_t) {
	if bytes == nil || length == 0 {
		return
	}
	raw := C.GoBytes(bytes, C.int(length))
	att, err := desktop.AttachmentFromBytes("", "image/png", raw)
	payload := desktop.DroppedFiles{X: int(x), Y: int(y)}
	if err != nil {
		payload.Problem = err.Error()
	} else {
		payload.Attachments = []chat.Attachment{att}
	}
	emitDropped(payload)
}
