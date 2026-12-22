//go:build darwin && cgo

package wallpaper

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework AppKit -framework WebKit -framework QuartzCore -framework AVFoundation -framework CoreMedia -framework ImageIO
#include <stdlib.h>
#import <AppKit/AppKit.h>
#import <AVFoundation/AVFoundation.h>
#import <ImageIO/ImageIO.h>
#import <QuartzCore/QuartzCore.h>
#import <WebKit/WebKit.h>

// The drawing is made for a window 900 points high, and grows with it.
static const CGFloat relayRidgeHeight = 900;
// How far a ridge slides before it is back where it began. Every wave in a
// ridge fits a whole number of times in it, so the loop has no seam.
static const CGFloat relayRidgeLoop = 2880;
static const int relayRidges = 6;

static CGColorRef relayColor(uint32_t rgb) {
    return [NSColor colorWithSRGBRed:((rgb >> 16) & 255) / 255.0
                               green:((rgb >> 8) & 255) / 255.0
                                blue:(rgb & 255) / 255.0
                               alpha:1].CGColor;
}

// RelayWallpaper sits under the page and never takes a click. macOS moves
// what is on it by itself, at the display's own rate, without the page.
@interface RelayWallpaper : NSView
@property (nonatomic, copy) NSString *kind;
@property (nonatomic, copy) NSString *path;
@property (nonatomic, assign) BOOL day;
@property (nonatomic, assign) BOOL still;
@property (nonatomic, assign) BOOL moving;
@property (nonatomic, strong) CALayer *picture;
@property (nonatomic, strong) CALayer *sky;
@property (nonatomic, strong) CAShapeLayer *sun;
@property (nonatomic, strong) NSMutableArray<CAShapeLayer *> *ridges;
@property (nonatomic, strong) AVQueuePlayer *player;
@property (nonatomic, strong) AVPlayerLooper *looper;
@property (nonatomic, assign) NSUInteger turn;
@property (nonatomic, assign) size_t frameIndex;
@property (nonatomic, assign) CFTimeInterval epoch;
@end

@implementation RelayWallpaper

- (instancetype)initWithFrame:(NSRect)frame {
    self = [super initWithFrame:frame];
    if (self) {
        self.layer = [CALayer layer];
        self.wantsLayer = YES;
        self.layer.masksToBounds = YES;
        self.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
        self.kind = @"none";
        self.hidden = YES;
        NSNotificationCenter *center = NSNotificationCenter.defaultCenter;
        [center addObserver:self selector:@selector(settle) name:NSProcessInfoPowerStateDidChangeNotification object:nil];
        [center addObserver:self selector:@selector(settle) name:NSApplicationDidHideNotification object:nil];
        [center addObserver:self selector:@selector(settle) name:NSApplicationDidUnhideNotification object:nil];
        [NSWorkspace.sharedWorkspace.notificationCenter addObserver:self selector:@selector(settle)
            name:NSWorkspaceAccessibilityDisplayOptionsDidChangeNotification object:nil];
    }
    return self;
}

- (void)dealloc {
    [NSNotificationCenter.defaultCenter removeObserver:self];
    [NSWorkspace.sharedWorkspace.notificationCenter removeObserver:self];
}

- (NSView *)hitTest:(NSPoint)point {
    (void)point;
    return nil;
}

- (void)viewDidMoveToWindow {
    [super viewDidMoveToWindow];
    if (self.window) {
        [NSNotificationCenter.defaultCenter addObserver:self selector:@selector(settle)
            name:NSWindowDidChangeOcclusionStateNotification object:self.window];
    }
    [self settle];
}

- (void)setFrameSize:(NSSize)size {
    [super setFrameSize:size];
    [self arrange];
}

- (void)viewDidChangeBackingProperties {
    [super viewDidChangeBackingProperties];
    [self arrange];
}

// clear takes down whatever is showing.
- (void)clear {
    self.turn++;
    [self.player pause];
    [self.looper disableLooping];
    self.looper = nil;
    self.player = nil;
    self.picture = nil;
    self.sky = nil;
    self.sun = nil;
    self.ridges = nil;
    self.frameIndex = 0;
    self.moving = NO;
    for (CALayer *layer in [self.layer.sublayers copy]) {
        [layer removeFromSuperlayer];
    }
}

- (void)showKind:(NSString *)kind path:(NSString *)path day:(BOOL)day still:(BOOL)still {
    BOOL same = [kind isEqualToString:self.kind] && [path isEqualToString:self.path];
    self.still = still;
    self.day = day;
    [CATransaction begin];
    CATransaction.disableActions = YES;
    if (!same) {
        self.kind = kind;
        self.path = path;
        [self clear];
        if ([kind isEqualToString:@"ridges"]) {
            [self buildRidges];
        } else if ([kind isEqualToString:@"picture"] || [kind isEqualToString:@"gif"]) {
            [self buildPicture];
        } else if ([kind isEqualToString:@"video"]) {
            [self buildVideo];
        }
        self.hidden = self.layer.sublayers.count == 0;
        [self arrange];
    }
    [self paint];
    [CATransaction commit];
    [self settle];
}

- (void)buildRidges {
    self.sky = [CALayer layer];
    self.sky.geometryFlipped = YES;
    [self.layer addSublayer:self.sky];
    self.sun = [CAShapeLayer layer];
    [self.sky addSublayer:self.sun];
    self.ridges = [NSMutableArray array];
    for (int k = 0; k < relayRidges; k++) {
        CAShapeLayer *ridge = [CAShapeLayer layer];
        ridge.anchorPoint = CGPointZero;
        [self.sky addSublayer:ridge];
        [self.ridges addObject:ridge];
    }
    self.epoch = CACurrentMediaTime();
}

// paint colours the ridges for a dark or a light theme.
- (void)paint {
    static const uint32_t night[] = {0x39406b, 0xe8b98f, 0x4a4d7c, 0x3a4170, 0x2c355f, 0x20294d, 0x161d3a, 0x0e1428};
    static const uint32_t light[] = {0xdfe8ee, 0xf3c9a0, 0xc9d8e0, 0xb7cbd6, 0xa6bdcb, 0x95b0c1, 0x86a4b7, 0x7899ae};
    const uint32_t *colors = self.day ? light : night;
    self.sky.backgroundColor = relayColor(colors[0]);
    self.sun.fillColor = relayColor(colors[1]);
    for (NSUInteger k = 0; k < self.ridges.count; k++) {
        self.ridges[k].fillColor = relayColor(colors[2 + k]);
    }
}

// wave is a sine that fits a whole number of times in the loop, as close to
// the wanted length as that allows.
static CGFloat relayWave(CGFloat x, CGFloat length, CGFloat phase) {
    CGFloat turns = MAX(1, round(relayRidgeLoop / (2 * M_PI * length)));
    return sin(2 * M_PI * turns * x / relayRidgeLoop + phase);
}

- (void)arrangeRidges {
    CGSize size = self.bounds.size;
    CGFloat scale = size.height / relayRidgeHeight, backing = self.window.backingScaleFactor ?: 2;
    if (!(scale > 0)) {
        return;
    }
    self.sky.frame = self.bounds;
    CGFloat radius = 74 * scale;
    self.sun.contentsScale = backing;
    self.sun.frame = CGRectMake(size.width * 0.757 - radius, 250 * scale - radius, 2 * radius, 2 * radius);
    CGPathRef disc = CGPathCreateWithEllipseInRect(self.sun.bounds, NULL);
    self.sun.path = disc;
    CGPathRelease(disc);
    for (int k = 0; k < relayRidges; k++) {
        CAShapeLayer *ridge = self.ridges[k];
        // The path is the loop and one window more, and starts above the
        // ridge's highest point.
        CGFloat base = 250 + k * 108, top = base - 64, end = relayRidgeLoop + size.width / scale;
        CGMutablePathRef path = CGPathCreateMutable();
        CGPathMoveToPoint(path, NULL, 0, size.height - top * scale);
        for (CGFloat x = 0;; x = MIN(x + 4, end)) {
            CGFloat y = base + relayWave(x, 210 - k * 14, k * 2) * (46 - k * 3) + relayWave(x, 67, k) * 13 + relayWave(x, 29, k * 5) * 4;
            CGPathAddLineToPoint(path, NULL, x * scale, (y - top) * scale);
            if (x >= end) {
                break;
            }
        }
        CGPathAddLineToPoint(path, NULL, end * scale, size.height - top * scale);
        CGPathCloseSubpath(path);
        ridge.contentsScale = backing;
        ridge.bounds = CGRectMake(0, 0, end * scale, MAX(0, size.height - top * scale));
        ridge.position = CGPointMake(0, top * scale);
        ridge.path = path;
        CGPathRelease(path);
        // Nearer ridges pass faster. The start is fixed, so a new size carries
        // on from the same place.
        CABasicAnimation *slide = [CABasicAnimation animationWithKeyPath:@"position.x"];
        slide.fromValue = @0;
        slide.toValue = @(-relayRidgeLoop * scale);
        slide.duration = relayRidgeLoop / (6 + k * 9);
        slide.repeatCount = HUGE_VALF;
        slide.beginTime = self.epoch;
        slide.removedOnCompletion = NO;
        slide.preferredFrameRateRange = CAFrameRateRangeMake(60, 120, 120);
        [ridge addAnimation:slide forKey:@"slide"];
    }
}

static CGImageRef relayCopyPicture(NSString *path, size_t index) CF_RETURNS_RETAINED {
    CGImageSourceRef source = CGImageSourceCreateWithURL((__bridge CFURLRef)[NSURL fileURLWithPath:path], NULL);
    if (!source) {
        return NULL;
    }
    // Turned the right way up, and no larger than the largest screens.
    NSDictionary *options = @{
        (id)kCGImageSourceCreateThumbnailFromImageAlways: @YES,
        (id)kCGImageSourceCreateThumbnailWithTransform: @YES,
        (id)kCGImageSourceShouldCacheImmediately: @YES,
        (id)kCGImageSourceThumbnailMaxPixelSize: @6016,
    };
    CGImageRef image = CGImageSourceCreateThumbnailAtIndex(source, index, (__bridge CFDictionaryRef)options);
    CFRelease(source);
    return image;
}

- (void)buildPicture {
    self.picture = [CALayer layer];
    self.picture.contentsGravity = kCAGravityResizeAspectFill;
    [self.layer addSublayer:self.picture];
    NSString *path = self.path;
    NSUInteger turn = self.turn;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        CGImageRef image = relayCopyPicture(path, 0);
        dispatch_async(dispatch_get_main_queue(), ^{
            // A GIF that already moves is not put back to its first frame.
            if (self.turn == turn && image && !self.picture.contents) {
                [CATransaction begin];
                CATransaction.disableActions = YES;
                self.picture.contents = (__bridge id)image;
                [CATransaction commit];
            }
            CGImageRelease(image);
        });
    });
}

- (void)playGif {
    NSUInteger turn = ++self.turn;
    NSDictionary *options = @{
        (id)kCGImageAnimationStartIndex: @(self.frameIndex),
        (id)kCGImageAnimationLoopCount: (id)kCFNumberPositiveInfinity,
    };
    __weak RelayWallpaper *weak = self;
    CGAnimateImageAtURLWithBlock((__bridge CFURLRef)[NSURL fileURLWithPath:self.path], (__bridge CFDictionaryRef)options,
        ^(size_t index, CGImageRef image, bool *stop) {
            RelayWallpaper *me = weak;
            if (!me || me.turn != turn) {
                *stop = true;
                return;
            }
            me.frameIndex = index;
            [CATransaction begin];
            CATransaction.disableActions = YES;
            me.picture.contents = (__bridge id)image;
            [CATransaction commit];
        });
}

- (void)buildVideo {
    AVURLAsset *asset = [AVURLAsset URLAssetWithURL:[NSURL fileURLWithPath:self.path] options:@{
        AVURLAssetReferenceRestrictionsKey: @(AVAssetReferenceRestrictionForbidAll),
        AVURLAssetPreferPreciseDurationAndTimingKey: @YES,
    }];
    AVPlayerLayer *layer = [AVPlayerLayer layer];
    layer.videoGravity = AVLayerVideoGravityResizeAspectFill;
    self.picture = layer;
    [self.layer addSublayer:layer];
    NSUInteger turn = self.turn;
    [asset loadTracksWithMediaType:AVMediaTypeVideo completionHandler:^(NSArray<AVAssetTrack *> *tracks, NSError *error) {
        (void)error;
        AVAssetTrack *track = tracks.firstObject;
        if (!track) {
            return;
        }
        // Only the pictures are played, so a wallpaper never holds the speakers.
        AVMutableComposition *silent = [AVMutableComposition composition];
        AVMutableCompositionTrack *copy = [silent addMutableTrackWithMediaType:AVMediaTypeVideo preferredTrackID:kCMPersistentTrackID_Invalid];
        if (![copy insertTimeRange:track.timeRange ofTrack:track atTime:kCMTimeZero error:NULL]) {
            return;
        }
        copy.preferredTransform = track.preferredTransform;
        dispatch_async(dispatch_get_main_queue(), ^{
            if (self.turn != turn) {
                return;
            }
            AVQueuePlayer *player = [AVQueuePlayer queuePlayerWithItems:@[]];
            player.muted = YES;
            player.allowsExternalPlayback = NO;
            player.preventsDisplaySleepDuringVideoPlayback = NO;
            self.looper = [AVPlayerLooper playerLooperWithPlayer:player templateItem:[AVPlayerItem playerItemWithAsset:silent]];
            self.player = player;
            layer.player = player;
            if (self.moving) {
                [player play];
            }
        });
    }];
}

- (void)arrange {
    [CATransaction begin];
    CATransaction.disableActions = YES;
    if (self.ridges) {
        [self arrangeRidges];
    }
    self.picture.frame = self.bounds;
    [CATransaction commit];
}

// settle starts or stops the movement. It stops when nobody can see it, in
// Low Power Mode, and when the person asked their Mac or Relay for less motion.
- (void)settle {
    if (!NSThread.isMainThread) {
        dispatch_async(dispatch_get_main_queue(), ^{ [self settle]; });
        return;
    }
    BOOL seen = self.window && (self.window.occlusionState & NSWindowOcclusionStateVisible) && !NSApp.hidden;
    BOOL move = seen && !self.still && ![self.kind isEqualToString:@"none"] && !NSProcessInfo.processInfo.lowPowerModeEnabled &&
                !NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion;
    if (self.sky) {
        // A stopped layer keeps its place, and goes on from there.
        if (move && self.sky.speed == 0) {
            CFTimeInterval held = self.sky.timeOffset;
            self.sky.speed = 1;
            self.sky.timeOffset = 0;
            self.sky.beginTime = 0;
            self.sky.beginTime = [self.sky convertTime:CACurrentMediaTime() fromLayer:nil] - held;
        } else if (!move && self.sky.speed != 0) {
            CFTimeInterval now = [self.sky convertTime:CACurrentMediaTime() fromLayer:nil];
            self.sky.speed = 0;
            self.sky.timeOffset = now;
        }
    }
    if (move == self.moving) {
        return;
    }
    self.moving = move;
    if (self.player) {
        move ? [self.player play] : [self.player pause];
    }
    if ([self.kind isEqualToString:@"gif"]) {
        if (move) {
            [self playGif];
        } else {
            self.turn++;
        }
    }
}
@end

static WKWebView *relayWallpaperPage(NSView *view) {
    if ([view isKindOfClass:[WKWebView class]]) {
        return (WKWebView *)view;
    }
    for (NSView *sub in view.subviews) {
        WKWebView *found = relayWallpaperPage(sub);
        if (found) {
            return found;
        }
    }
    return nil;
}

static RelayWallpaper *relayWallpaperIn(NSView *content) {
    for (NSView *sub in content.subviews) {
        if ([sub isKindOfClass:[RelayWallpaper class]]) {
            return (RelayWallpaper *)sub;
        }
    }
    return nil;
}

static void relayInstallWallpaper(void *nsWindow) {
    NSWindow *window = (__bridge NSWindow *)nsWindow;
    dispatch_async(dispatch_get_main_queue(), ^{
        NSView *content = window.contentView;
        WKWebView *page = relayWallpaperPage(content);
        if (!page || relayWallpaperIn(content)) {
            return;
        }
        [content addSubview:[[RelayWallpaper alloc] initWithFrame:content.bounds] positioned:NSWindowBelow relativeTo:nil];
        // The page is see-through from here on. What it leaves open shows
        // the wallpaper, or the window's own colour when there is none.
        @try {
            [page setValue:@NO forKey:@"drawsBackground"];
        } @catch (__unused NSException *e) {
        }
    });
}

static void relayShowWallpaper(void *nsWindow, const char *kind, const char *path, int day, int still) {
    NSWindow *window = (__bridge NSWindow *)nsWindow;
    NSString *k = @(kind), *p = @(path);
    dispatch_async(dispatch_get_main_queue(), ^{
        [relayWallpaperIn(window.contentView) showKind:k path:p day:day != 0 still:still != 0];
    });
}
*/
import "C"

import "unsafe"

func install(window unsafe.Pointer) { C.relayInstallWallpaper(window) }

func show(window unsafe.Pointer, v View, path string) {
	kind, file := C.CString(string(v.Kind)), C.CString(path)
	defer C.free(unsafe.Pointer(kind))
	defer C.free(unsafe.Pointer(file))
	C.relayShowWallpaper(window, kind, file, cBool(v.Day), cBool(v.Still))
}

func cBool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}
