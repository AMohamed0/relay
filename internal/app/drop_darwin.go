//go:build darwin && cgo

package app

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework AppKit
#import <Foundation/Foundation.h>
#import <AppKit/AppKit.h>
#include <stdlib.h>
#include <string.h>

extern void relayDropPathsCallback(int x, int y, const char *joinedPaths, const char *cleanupDir);
extern void relayDropImageCallback(int x, int y, const void *bytes, size_t len);

static NSData *relayDropConvertToPNG(NSData *data) {
    if (!data || data.length == 0) {
        return nil;
    }
    NSBitmapImageRep *rep = [NSBitmapImageRep imageRepWithData:data];
    if (!rep) {
        NSImage *img = [[NSImage alloc] initWithData:data];
        if (!img) {
            return nil;
        }
        NSData *tiff = [img TIFFRepresentation];
        if (!tiff) {
            return nil;
        }
        rep = [NSBitmapImageRep imageRepWithData:tiff];
    }
    if (!rep) {
        return nil;
    }
    return [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
}

@interface RelayDropView : NSView
@property (nonatomic, strong) NSOperationQueue *promiseQueue;
@property (nonatomic, assign) BOOL dragAccepted;
@end

@implementation RelayDropView

- (instancetype)initWithFrame:(NSRect)frameRect {
    self = [super initWithFrame:frameRect];
    if (self) {
        _promiseQueue = [[NSOperationQueue alloc] init];
        _promiseQueue.maxConcurrentOperationCount = 1;
        NSMutableArray<NSPasteboardType> *types = [NSMutableArray array];
        [types addObjectsFromArray:[NSFilePromiseReceiver readableDraggedTypes]];
        [types addObject:NSPasteboardTypeFileURL];
        [types addObject:NSPasteboardTypePNG];
        [types addObject:NSPasteboardTypeTIFF];
        [self registerForDraggedTypes:types];
    }
    return self;
}

// Pass all mouse, scroll, hover and hit-testing events straight through to WKWebView.
- (NSView *)hitTest:(NSPoint)point {
    (void)point;
    return nil;
}

- (BOOL)hasSupportedContent:(NSPasteboard *)pb {
    if (!pb) {
        return NO;
    }
    NSArray<NSPasteboardType> *types = [pb types];
    if ([types containsObject:NSPasteboardTypePNG] || [types containsObject:NSPasteboardTypeTIFF] || [types containsObject:NSPasteboardTypeFileURL]) {
        return YES;
    }
    if ([pb canReadObjectForClasses:@[[NSFilePromiseReceiver class]] options:nil]) {
        return YES;
    }
    if ([pb canReadObjectForClasses:@[[NSURL class]] options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}]) {
        return YES;
    }
    return NO;
}

- (NSDragOperation)draggingEntered:(id<NSDraggingInfo>)sender {
    self.dragAccepted = [self hasSupportedContent:[sender draggingPasteboard]];
    return self.dragAccepted ? NSDragOperationCopy : NSDragOperationNone;
}

- (NSDragOperation)draggingUpdated:(id<NSDraggingInfo>)sender {
    (void)sender;
    return self.dragAccepted ? NSDragOperationCopy : NSDragOperationNone;
}

- (void)draggingExited:(id<NSDraggingInfo>)sender {
    (void)sender;
    self.dragAccepted = NO;
}

- (void)concludeDragOperation:(id<NSDraggingInfo>)sender {
    (void)sender;
    self.dragAccepted = NO;
}

- (BOOL)prepareForDragOperation:(id<NSDraggingInfo>)sender {
    self.dragAccepted = [self hasSupportedContent:[sender draggingPasteboard]];
    return self.dragAccepted;
}

- (BOOL)performDragOperation:(id<NSDraggingInfo>)sender {
    NSPasteboard *pb = [sender draggingPasteboard];
    NSPoint loc = [self convertPoint:[sender draggingLocation] fromView:nil];
    int x = (int)loc.x;
    int y = (int)(self.bounds.size.height - loc.y);

    // 1. File promises (used by macOS floating screenshot thumbnails).
    NSArray<NSFilePromiseReceiver *> *promises = [pb readObjectsForClasses:@[[NSFilePromiseReceiver class]] options:nil];
    if (promises && promises.count > 0) {
        NSString *dir = [NSTemporaryDirectory() stringByAppendingPathComponent:
            [NSString stringWithFormat:@"relay-drop-%@", [[NSUUID UUID] UUIDString]]];
        NSDictionary *attrs = @{NSFilePosixPermissions: @0700};
        NSError *dirErr = nil;
        if (![[NSFileManager defaultManager] createDirectoryAtPath:dir withIntermediateDirectories:YES attributes:attrs error:&dirErr]) {
            return NO;
        }
        NSURL *destURL = [NSURL fileURLWithPath:dir isDirectory:YES];
        dispatch_group_t group = dispatch_group_create();
        NSMutableArray<NSString *> *paths = [NSMutableArray array];
        NSLock *lock = [[NSLock alloc] init];

        for (NSFilePromiseReceiver *receiver in promises) {
            NSUInteger expected = receiver.fileNames.count;
            if (expected == 0) {
                expected = 1;
            }
            __block NSUInteger remaining = expected;
            for (NSUInteger i = 0; i < expected; i++) {
                dispatch_group_enter(group);
            }
            [receiver receivePromisedFilesAtDestination:destURL options:@{} operationQueue:self.promiseQueue reader:^(NSURL *fileURL, NSError *errorOrNil) {
                BOOL shouldLeave = NO;
                [lock lock];
                if (!errorOrNil && fileURL && fileURL.isFileURL && fileURL.path.length > 0) {
                    [paths addObject:fileURL.path];
                }
                if (remaining > 0) {
                    remaining--;
                    shouldLeave = YES;
                }
                [lock unlock];
                if (shouldLeave) {
                    dispatch_group_leave(group);
                }
            }];
        }

        dispatch_group_notify(group, dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            NSString *joined = [paths componentsJoinedByString:@"\n"];
            relayDropPathsCallback(x, y, joined.UTF8String ?: "", dir.UTF8String ?: "");
        });
        return YES;
    }

    // 2. Local file URLs (Finder, Preview, Desktop screenshots).
    NSArray<NSURL *> *urls = [pb readObjectsForClasses:@[[NSURL class]] options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}];
    if (urls && urls.count > 0) {
        NSMutableArray<NSString *> *paths = [NSMutableArray arrayWithCapacity:urls.count];
        for (NSURL *u in urls) {
            if (u.isFileURL && u.path.length > 0) {
                [paths addObject:u.path];
            }
        }
        if (paths.count > 0) {
            NSString *joined = [paths componentsJoinedByString:@"\n"];
            dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
                relayDropPathsCallback(x, y, joined.UTF8String ?: "", "");
            });
            return YES;
        }
    }

    // 3. Direct image data (PNG or TIFF).
    NSData *png = [pb dataForType:NSPasteboardTypePNG];
    NSData *tiff = (!png || png.length == 0) ? [pb dataForType:NSPasteboardTypeTIFF] : nil;
    if ((png && png.length > 0) || (tiff && tiff.length > 0)) {
        NSData *pngCopy = png ? [png copy] : nil;
        NSData *tiffCopy = tiff ? [tiff copy] : nil;
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            @autoreleasepool {
                NSData *out = pngCopy;
                if ((!out || out.length == 0) && tiffCopy && tiffCopy.length > 0) {
                    out = relayDropConvertToPNG(tiffCopy);
                }
                if (out && out.length > 0) {
                    relayDropImageCallback(x, y, out.bytes, out.length);
                }
            }
        });
        return YES;
    }

    return NO;
}

@end

static void relayInstallDropView(void *nsWindowPtr) {
    if (!nsWindowPtr) {
        return;
    }
    NSWindow *win = (__bridge NSWindow *)nsWindowPtr;
    dispatch_async(dispatch_get_main_queue(), ^{
        NSView *content = [win contentView];
        if (!content) {
            return;
        }
        for (NSView *sub in content.subviews) {
            if ([sub isKindOfClass:[RelayDropView class]]) {
                return;
            }
        }
        RelayDropView *dropView = [[RelayDropView alloc] initWithFrame:content.bounds];
        dropView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
        [content addSubview:dropView positioned:NSWindowAbove relativeTo:nil];
    });
}
*/
import "C"

import (
	_ "unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/AMohamed0/relay/internal/desktop"
)

func installNativeDrop(window *application.WebviewWindow, emit func(event string, data any)) {
	if window == nil || emit == nil {
		return
	}
	setDropSink(func(payload desktop.DroppedFiles) {
		emit(desktop.FilesDropped, payload)
	})
	if native := window.NativeWindow(); native != nil {
		C.relayInstallDropView(native)
	}
}
