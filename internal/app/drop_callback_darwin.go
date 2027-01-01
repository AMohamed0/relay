//go:build darwin && cgo

package app

import "C"

import (
	"log"
	"strings"
	"sync/atomic"
	"unsafe"

	"github.com/AMohamed0/relay/internal/desktop"
)

// dropped takes what is dropped on the window.
var dropped atomic.Pointer[desktop.Backend]

//export relayDropPathsCallback
func relayDropPathsCallback(x C.int, y C.int, joinedPaths *C.char, cleanupDir *C.char) {
	var paths []string
	for path := range strings.SplitSeq(C.GoString(joinedPaths), "\n") {
		if path != "" {
			paths = append(paths, path)
		}
	}
	dropped.Load().Drop(int(x), int(y), paths, C.GoString(cleanupDir))
}

//export relayDropImageCallback
func relayDropImageCallback(x C.int, y C.int, bytes unsafe.Pointer, length C.size_t, tiff C.int) {
	ext := ".png"
	if tiff != 0 {
		ext = ".tiff"
	}
	path, dir, err := desktop.PictureFile(C.GoBytes(bytes, C.int(length)), ext)
	if err != nil {
		log.Printf("taking a dropped picture: %v", err)
	}
	dropped.Load().Drop(int(x), int(y), []string{path}, dir)
}

//export relayDragCallback
func relayDragCallback(x C.int, y C.int, over C.int) {
	dropped.Load().Emit(desktop.FilesDragged, desktop.DraggedFiles{X: int(x), Y: int(y), Over: over != 0})
}
