//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework AppKit -framework CoreGraphics
#import <Foundation/Foundation.h>
#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#include <stdlib.h>
#include <string.h>

static int relayHasScreenCaptureAccess(void) {
    return CGPreflightScreenCaptureAccess() ? 1 : 0;
}

static void relayRequestScreenCaptureAccess(void) {
    CGRequestScreenCaptureAccess();
}

static void *relayImageDataToPNG(const void *bytes, size_t len, size_t *outLen) {
    @autoreleasepool {
        *outLen = 0;
        if (!bytes || len == 0) {
            return NULL;
        }
        NSData *data = [NSData dataWithBytesNoCopy:(void *)bytes length:len freeWhenDone:NO];
        NSBitmapImageRep *rep = [NSBitmapImageRep imageRepWithData:data];
        if (!rep) {
            NSImage *img = [[NSImage alloc] initWithData:data];
            if (!img) {
                return NULL;
            }
            NSData *tiff = [img TIFFRepresentation];
            if (!tiff) {
                return NULL;
            }
            rep = [NSBitmapImageRep imageRepWithData:tiff];
        }
        if (!rep) {
            return NULL;
        }
        NSData *png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
        if (!png || png.length == 0) {
            return NULL;
        }
        void *copy = malloc(png.length);
        if (!copy) {
            return NULL;
        }
        memcpy(copy, png.bytes, png.length);
        *outLen = png.length;
        return copy;
    }
}

// relayReadClipboardImage reads an image or single image file URL from the
// general pasteboard without logging its contents. Returns:
//   0 = no image on pasteboard
//   1 = PNG bytes returned in outBytes/outLen
//   2 = single file path returned in outPath
static int relayReadClipboardImage(void **outBytes, size_t *outLen, char **outPath) {
    @autoreleasepool {
        *outBytes = NULL;
        *outLen = 0;
        *outPath = NULL;
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        if (!pb) {
            return 0;
        }

        // Prefer direct PNG data from screenshot / copy-image operations.
        NSData *png = [pb dataForType:NSPasteboardTypePNG];
        if (png && png.length > 0) {
            void *copy = malloc(png.length);
            if (!copy) {
                return 0;
            }
            memcpy(copy, png.bytes, png.length);
            *outBytes = copy;
            *outLen = png.length;
            return 1;
        }

        // Fall back to TIFF (common on macOS Preview / Finder / clipboard) and convert to PNG.
        NSData *tiff = [pb dataForType:NSPasteboardTypeTIFF];
        if (tiff && tiff.length > 0) {
            void *converted = relayImageDataToPNG(tiff.bytes, tiff.length, outLen);
            if (converted && *outLen > 0) {
                *outBytes = converted;
                return 1;
            }
        }

        // Finally check if the pasteboard carries a single local file URL (e.g. Finder Cmd+C).
        NSArray *urls = [pb readObjectsForClasses:@[[NSURL class]] options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}];
        if (urls && urls.count == 1) {
            NSURL *url = urls[0];
            if (url.isFileURL && url.path.length > 0) {
                const char *utf8 = url.path.UTF8String;
                if (utf8) {
                    *outPath = strdup(utf8);
                    return 2;
                }
            }
        }
        return 0;
    }
}
*/
import "C"

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"unsafe"
)

const screenCaptureBinary = "/usr/sbin/screencapture"

func canCaptureScreen() bool {
	_, err := os.Stat(screenCaptureBinary)
	return err == nil
}

func captureScreenRegion(ctx context.Context) (CaptureResult, error) {
	if !canCaptureScreen() {
		return CaptureResult{}, errors.New("Screenshot capture is not available on this system.")
	}
	hadAccess := C.relayHasScreenCaptureAccess() != 0
	dir, err := os.MkdirTemp("", "relay-capture-*")
	if err != nil {
		return CaptureResult{}, errors.New("Relay could not prepare a temporary screenshot file.")
	}
	defer os.RemoveAll(dir)
	if err := os.Chmod(dir, 0o700); err != nil {
		return CaptureResult{}, errors.New("Relay could not secure the temporary screenshot folder.")
	}
	target := filepath.Join(dir, "screenshot.png")
	// Interactive region selection (-i), silent shutter (-x), PNG format (-t png).
	// Pressing Escape exits cleanly without writing the target file.
	cmd := exec.CommandContext(ctx, screenCaptureBinary, "-i", "-x", "-t", "png", target)
	err = cmd.Run()
	if ctx.Err() != nil {
		return CaptureResult{Canceled: true}, nil
	}
	info, statErr := os.Stat(target)
	if statErr != nil || info.Size() == 0 {
		// If screen recording access is denied, guide the person directly to System Settings.
		if !hadAccess || C.relayHasScreenCaptureAccess() == 0 || err != nil {
			if C.relayHasScreenCaptureAccess() == 0 {
				C.relayRequestScreenCaptureAccess()
				return CaptureResult{}, errors.New("Screen Recording access was denied. Allow Relay in System Settings -> Privacy & Security -> Screen Recording.")
			}
		}
		if err != nil {
			return CaptureResult{}, errors.New("Relay could not capture that screenshot.")
		}
		// Clean exit with no file written means the person pressed Escape to cancel.
		return CaptureResult{Canceled: true}, nil
	}
	if info.Size() > 6<<20 {
		return CaptureResult{}, errors.New("Attachments are limited to 6 MB per message.")
	}
	raw, readErr := os.ReadFile(target)
	if readErr != nil || len(raw) == 0 {
		return CaptureResult{}, errors.New("Relay could not read that screenshot.")
	}
	name := "screenshot-" + time.Now().Format("20060102-150405") + ".png"
	attachment, err := AttachmentFromBytes(name, "image/png", raw)
	if err != nil {
		return CaptureResult{}, err
	}
	return CaptureResult{Attachment: &attachment}, nil
}

func readClipboardImage(_ context.Context) (CaptureResult, error) {
	var rawPtr unsafe.Pointer
	var rawLen C.size_t
	var pathPtr *C.char
	kind := C.relayReadClipboardImage(&rawPtr, &rawLen, &pathPtr)
	switch kind {
	case 1:
		defer C.free(rawPtr)
		raw := C.GoBytes(rawPtr, C.int(rawLen))
		attachment, err := AttachmentFromBytes(defaultAttachmentName("image/png"), "image/png", raw)
		if err != nil {
			return CaptureResult{}, err
		}
		return CaptureResult{Attachment: &attachment}, nil
	case 2:
		defer C.free(unsafe.Pointer(pathPtr))
		path := C.GoString(pathPtr)
		if mediaTypeFromName(path) == "" {
			return CaptureResult{Canceled: true}, nil
		}
		attachment, err := AttachmentFromFile(path)
		if err != nil {
			return CaptureResult{}, err
		}
		return CaptureResult{Attachment: &attachment}, nil
	default:
		return CaptureResult{Canceled: true}, nil
	}
}

func convertImageToPNG(raw []byte) ([]byte, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var outLen C.size_t
	ptr := C.relayImageDataToPNG(unsafe.Pointer(&raw[0]), C.size_t(len(raw)), &outLen)
	if ptr == nil || outLen == 0 {
		return nil, false
	}
	defer C.free(ptr)
	return C.GoBytes(ptr, C.int(outLen)), true
}
