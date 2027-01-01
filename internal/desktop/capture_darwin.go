//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework AppKit -framework CoreGraphics -framework ImageIO -framework UniformTypeIdentifiers
#import <Foundation/Foundation.h>
#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <ImageIO/ImageIO.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#include <stdlib.h>
#include <string.h>
#include <sys/clonefile.h>

static int relayHasScreenCaptureAccess(void) {
    return CGPreflightScreenCaptureAccess() ? 1 : 0;
}

static void relayRequestScreenCaptureAccess(void) {
    CGRequestScreenCaptureAccess();
}

// relayPictureSide is the longer side of a picture in pixels, or 0 when it
// cannot be read.
static long relayPictureSide(const char *path) {
    @autoreleasepool {
        NSURL *url = [NSURL fileURLWithPath:[NSString stringWithUTF8String:path]];
        CGImageSourceRef source = CGImageSourceCreateWithURL((__bridge CFURLRef)url, NULL);
        if (!source) {
            return 0;
        }
        NSDictionary *about = CFBridgingRelease(CGImageSourceCopyPropertiesAtIndex(source, 0, NULL));
        CFRelease(source);
        return MAX([about[(id)kCGImagePropertyPixelWidth] longValue], [about[(id)kCGImagePropertyPixelHeight] longValue]);
    }
}

static NSData *relayEncode(CGImageRef image, CFStringRef type) {
    NSMutableData *out = [NSMutableData data];
    CGImageDestinationRef to = CGImageDestinationCreateWithData((__bridge CFMutableDataRef)out, type, 1, NULL);
    if (!to) {
        return nil;
    }
    CGImageDestinationAddImage(to, image, (__bridge CFDictionaryRef)@{(id)kCGImageDestinationLossyCompressionQuality: @0.85});
    BOOL done = CGImageDestinationFinalize(to);
    CFRelease(to);
    return done ? out : nil;
}

// relayOnWhite puts a picture on white, as JPEG has no transparency.
static CGImageRef relayOnWhite(CGImageRef image) {
    size_t w = CGImageGetWidth(image), h = CGImageGetHeight(image);
    CGColorSpaceRef space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    CGContextRef ctx = CGBitmapContextCreate(NULL, w, h, 8, 0, space, kCGImageAlphaNoneSkipLast);
    CGColorSpaceRelease(space);
    if (!ctx) {
        return NULL;
    }
    CGContextSetRGBFillColor(ctx, 1, 1, 1, 1);
    CGContextFillRect(ctx, CGRectMake(0, 0, w, h));
    CGContextDrawImage(ctx, CGRectMake(0, 0, w, h), image);
    CGImageRef out = CGBitmapContextCreateImage(ctx);
    CGContextRelease(ctx);
    return out;
}

// relayShrinkPicture makes a picture fit maxBytes and maxSide, keeping as many
// of its pixels as it can. It tries PNG first when asked to, and then JPEG.
static void *relayShrinkPicture(const char *path, size_t maxBytes, long maxSide, int tryPNG, size_t *outLen, int *isPNG) {
    @autoreleasepool {
        *outLen = 0;
        *isPNG = 0;
        NSURL *url = [NSURL fileURLWithPath:[NSString stringWithUTF8String:path]];
        CGImageSourceRef source = CGImageSourceCreateWithURL((__bridge CFURLRef)url, NULL);
        if (!source) {
            return NULL;
        }
        long side = MIN(relayPictureSide(path), maxSide);
        NSData *found = nil;
        for (int step = 0; step < 8 && side > 0 && !found; step++, side = side * 3 / 4) {
            @autoreleasepool {
                NSDictionary *how = @{
                    (id)kCGImageSourceCreateThumbnailFromImageAlways: @YES,
                    (id)kCGImageSourceCreateThumbnailWithTransform: @YES,
                    (id)kCGImageSourceThumbnailMaxPixelSize: @(side),
                };
                CGImageRef image = CGImageSourceCreateThumbnailAtIndex(source, 0, (__bridge CFDictionaryRef)how);
                if (!image) {
                    break;
                }
                if (tryPNG && step == 0) {
                    NSData *png = relayEncode(image, (__bridge CFStringRef)UTTypePNG.identifier);
                    if (png.length > 0 && png.length <= maxBytes) {
                        found = png;
                        *isPNG = 1;
                    }
                }
                if (!found) {
                    CGImageRef flat = relayOnWhite(image);
                    NSData *jpeg = flat ? relayEncode(flat, (__bridge CFStringRef)UTTypeJPEG.identifier) : nil;
                    CGImageRelease(flat);
                    if (jpeg.length > 0 && jpeg.length <= maxBytes) {
                        found = jpeg;
                    }
                }
                CGImageRelease(image);
            }
        }
        CFRelease(source);
        void *copy = found ? malloc(found.length) : NULL;
        if (copy) {
            memcpy(copy, found.bytes, found.length);
            *outLen = found.length;
        }
        return copy;
    }
}

// relayReadClipboard reads the files on the clipboard, or else its picture,
// without logging either. Returns:
//   0 = neither
//   1 = a PNG in outBytes/outLen
//   2 = a TIFF in outBytes/outLen
//   3 = file paths in outPaths, one on each line
static int relayReadClipboard(void **outBytes, size_t *outLen, char **outPaths) {
    @autoreleasepool {
        *outBytes = NULL;
        *outLen = 0;
        *outPaths = NULL;
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        // Files come first: Finder puts a picture of a file's icon next to it.
        NSMutableArray<NSString *> *paths = [NSMutableArray array];
        for (NSURL *url in [pb readObjectsForClasses:@[[NSURL class]] options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}]) {
            if (url.path.length > 0) {
                [paths addObject:url.path];
            }
        }
        if (paths.count > 0) {
            *outPaths = strdup([paths componentsJoinedByString:@"\n"].UTF8String);
            return *outPaths ? 3 : 0;
        }
        for (NSPasteboardType type in @[NSPasteboardTypePNG, NSPasteboardTypeTIFF]) {
            NSData *data = [pb dataForType:type];
            void *copy = data.length > 0 ? malloc(data.length) : NULL;
            if (copy) {
                memcpy(copy, data.bytes, data.length);
                *outBytes = copy;
                *outLen = data.length;
                return type == NSPasteboardTypePNG ? 1 : 2;
            }
        }
        return 0;
    }
}

static int relayClone(const char *from, const char *to) {
    return clonefile(from, to, 0);
}
*/
import "C"

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"github.com/AMohamed0/relay/internal/chat"
)

const screenCaptureBinary = "/usr/sbin/screencapture"

func canCaptureScreen() bool {
	_, err := os.Stat(screenCaptureBinary)
	return err == nil
}

func captureScreenRegion(ctx context.Context, attach func(path string) (chat.Attachment, error)) (CaptureResult, error) {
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
	target := filepath.Join(dir, "screenshot-"+time.Now().Format("20060102-150405")+".png")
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
	attachment, err := attach(target)
	if err != nil {
		return CaptureResult{}, err
	}
	return CaptureResult{Attachment: &attachment}, nil
}

// clipboardFiles are the files on the clipboard, or its picture written to a
// file in a folder that the caller removes.
func clipboardFiles() (paths []string, cleanup string, err error) {
	var bytes unsafe.Pointer
	var length C.size_t
	var joined *C.char
	kind := C.relayReadClipboard(&bytes, &length, &joined)
	defer C.free(bytes)
	defer C.free(unsafe.Pointer(joined))
	switch kind {
	case 1, 2:
		ext := ".png"
		if kind == 2 {
			ext = ".tiff"
		}
		path, dir, err := PictureFile(C.GoBytes(bytes, C.int(length)), ext)
		return []string{path}, dir, err
	case 3:
		return strings.Split(C.GoString(joined), "\n"), "", nil
	}
	return nil, "", nil
}

func pictureSide(path string) int {
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	return int(C.relayPictureSide(p))
}

// shrinkPicture makes a picture fit, as PNG when tryPNG is set and that is
// small enough, and else as JPEG. It answers nothing when it cannot be read.
func shrinkPicture(path string, maxBytes, maxSide int, tryPNG bool) (raw []byte, png bool) {
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	var length C.size_t
	var isPNG, try C.int
	if tryPNG {
		try = 1
	}
	out := C.relayShrinkPicture(p, C.size_t(maxBytes), C.long(maxSide), try, &length, &isPNG)
	if out == nil {
		return nil, false
	}
	defer C.free(out)
	return C.GoBytes(out, C.int(length)), isPNG == 1
}

// cloneFile copies a file without taking up space, where the disk can.
func cloneFile(from, to string) bool {
	a, b := C.CString(from), C.CString(to)
	defer C.free(unsafe.Pointer(a))
	defer C.free(unsafe.Pointer(b))
	return C.relayClone(a, b) == 0
}
