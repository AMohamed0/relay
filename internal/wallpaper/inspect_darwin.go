//go:build darwin && cgo

package wallpaper

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework AVFoundation -framework CoreGraphics -framework CoreMedia -framework ImageIO
#include <stdlib.h>
#import <AVFoundation/AVFoundation.h>
#import <CoreGraphics/CoreGraphics.h>
#import <ImageIO/ImageIO.h>

// What reading a file came to.
enum { relayRead = 0, relayUnreadable = 1, relayTooLarge = 2 };

static bool relaySample(CGImageRef image, int width, int height, uint8_t *out) {
    CGColorSpaceRef space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    CGContextRef context = CGBitmapContextCreate(out, width, height, 8, width * 4, space,
        (CGBitmapInfo)kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
    CGColorSpaceRelease(space);
    if (!context) {
        return false;
    }
    CGContextSetInterpolationQuality(context, kCGInterpolationMedium);
    CGContextDrawImage(context, CGRectMake(0, 0, width, height), image);
    CGContextRelease(context);
    return true;
}

static int relaySamplePicture(const char *path, double maxSide, double maxPixels, int width, int height, int frames, uint8_t *out, int *got) {
    @autoreleasepool {
        CGImageSourceRef source = CGImageSourceCreateWithURL((__bridge CFURLRef)[NSURL fileURLWithPath:@(path)], NULL);
        if (!source) {
            return relayUnreadable;
        }
        // The size is read before anything is unpacked.
        NSDictionary *facts = CFBridgingRelease(CGImageSourceCopyPropertiesAtIndex(source, 0, NULL));
        double w = [facts[(id)kCGImagePropertyPixelWidth] doubleValue], h = [facts[(id)kCGImagePropertyPixelHeight] doubleValue];
        size_t count = CGImageSourceGetCount(source);
        if (w < 1 || h < 1 || count < 1) {
            CFRelease(source);
            return relayUnreadable;
        }
        if (w > maxSide || h > maxSide || w * h > maxPixels) {
            CFRelease(source);
            return relayTooLarge;
        }
        NSDictionary *options = @{
            (id)kCGImageSourceCreateThumbnailFromImageAlways: @YES,
            (id)kCGImageSourceThumbnailMaxPixelSize: @480,
        };
        size_t want = MIN((size_t)frames, count);
        for (size_t i = 0; i < want; i++) {
            CGImageRef image = CGImageSourceCreateThumbnailAtIndex(source, i * count / want, (__bridge CFDictionaryRef)options);
            if (!image) {
                continue;
            }
            if (relaySample(image, width, height, out + (size_t)*got * width * height * 4)) {
                (*got)++;
            }
            CGImageRelease(image);
        }
        CFRelease(source);
        return *got > 0 ? relayRead : relayUnreadable;
    }
}

static int relaySampleVideo(const char *path, double maxPixels, int width, int height, int frames, uint8_t *out, int *got) {
    @autoreleasepool {
        // A video that points at other files or addresses is not followed.
        AVURLAsset *asset = [AVURLAsset URLAssetWithURL:[NSURL fileURLWithPath:@(path)] options:@{
            AVURLAssetReferenceRestrictionsKey: @(AVAssetReferenceRestrictionForbidAll),
        }];
        __block AVAssetTrack *track = nil;
        dispatch_semaphore_t loaded = dispatch_semaphore_create(0);
        [asset loadTracksWithMediaType:AVMediaTypeVideo completionHandler:^(NSArray<AVAssetTrack *> *tracks, NSError *error) {
            (void)error;
            track = tracks.firstObject;
            dispatch_semaphore_signal(loaded);
        }];
        if (dispatch_semaphore_wait(loaded, dispatch_time(DISPATCH_TIME_NOW, 20 * NSEC_PER_SEC)) != 0 || !track) {
            return relayUnreadable;
        }
        CGSize size = track.naturalSize;
        double length = CMTimeGetSeconds(track.timeRange.duration);
        if (!(size.width >= 1) || !(size.height >= 1) || !(length > 0) || !asset.playable) {
            return relayUnreadable;
        }
        if (size.width * size.height > maxPixels) {
            return relayTooLarge;
        }
        AVAssetImageGenerator *generator = [AVAssetImageGenerator assetImageGeneratorWithAsset:asset];
        generator.maximumSize = CGSizeMake(480, 480);
        NSMutableArray<NSValue *> *times = [NSMutableArray array];
        for (int i = 0; i < frames; i++) {
            [times addObject:[NSValue valueWithCMTime:CMTimeMakeWithSeconds(length * i / frames, 600)]];
        }
        dispatch_semaphore_t drawn = dispatch_semaphore_create(0);
        NSLock *lock = [[NSLock alloc] init];
        __block NSUInteger left = times.count;
        __block bool closed = false;
        [generator generateCGImagesAsynchronouslyForTimes:times completionHandler:^(CMTime wanted, CGImageRef image, CMTime actual, AVAssetImageGeneratorResult result, NSError *error) {
            (void)wanted; (void)actual; (void)error;
            [lock lock];
            if (!closed && result == AVAssetImageGeneratorSucceeded && image && relaySample(image, width, height, out + (size_t)*got * width * height * 4)) {
                (*got)++;
            }
            BOOL last = --left == 0;
            [lock unlock];
            if (last) {
                dispatch_semaphore_signal(drawn);
            }
        }];
        dispatch_semaphore_wait(drawn, dispatch_time(DISPATCH_TIME_NOW, 30 * NSEC_PER_SEC));
        // Nothing is written once this returns: the memory is the caller's.
        [lock lock];
        closed = true;
        int read = *got;
        [lock unlock];
        [generator cancelAllCGImageGeneration];
        return read > 0 ? relayRead : relayUnreadable;
    }
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

// The largest picture Relay opens.
const (
	// maxSide bounds each side, and maxPixels the whole picture, so that a
	// small file cannot unpack into more memory than the Mac has.
	maxSide   = 20000
	maxPixels = 120_000_000
	// maxGIFPixels is lower, since every frame is unpacked as it plays.
	maxGIFPixels = 16_000_000
	// maxVideoPixels is 8K, with room for other shapes.
	maxVideoPixels = 36_000_000
)

// inspect has macOS open the copy, and reads its tone.
func inspect(path string, kind Kind) (Tone, error) {
	const frame = sampleWidth * sampleHeight * 4
	pixels := C.calloc(sampleFrames, frame)
	if pixels == nil {
		return Tone{}, errors.New("could not read that file")
	}
	defer C.free(pixels)
	file := C.CString(path)
	defer C.free(unsafe.Pointer(file))
	var got, result C.int
	out := (*C.uint8_t)(pixels)
	switch kind {
	case Video:
		result = C.relaySampleVideo(file, maxVideoPixels, sampleWidth, sampleHeight, sampleFrames, out, &got)
	case GIF:
		result = C.relaySamplePicture(file, maxSide, maxGIFPixels, sampleWidth, sampleHeight, sampleFrames, out, &got)
	default:
		result = C.relaySamplePicture(file, maxSide, maxPixels, sampleWidth, sampleHeight, 1, out, &got)
	}
	switch result {
	case C.relayRead:
		return tone(C.GoBytes(pixels, got*frame)), nil
	case C.relayTooLarge:
		return Tone{}, errors.New("that picture has too many pixels for a wallpaper. Choose a smaller one")
	}
	return Tone{}, errors.New("could not read that file. It may be damaged, or made in a way macOS cannot play")
}
