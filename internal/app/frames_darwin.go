//go:build darwin && cgo

package app

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework AppKit -framework WebKit
#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>

// WebKit's own switches. Safari shows them as feature flags.
@interface WKPreferences (RelayFeatures)
+ (NSArray *)_features;
- (void)_setEnabled:(BOOL)enabled forFeature:(id)feature;
@end

static WKWebView *relayFindWebView(NSView *view) {
    if ([view isKindOfClass:[WKWebView class]]) {
        return (WKWebView *)view;
    }
    for (NSView *sub in view.subviews) {
        WKWebView *found = relayFindWebView(sub);
        if (found) {
            return found;
        }
    }
    return nil;
}

// WebKit keeps a page's own drawing near 60 frames a second unless told
// otherwise, even on a display that shows 120. Scrolling by hand is drawn
// apart from the page and is not held back, but text arriving, animations
// and scrolling the page does itself are. Without the switch, the page draws
// at the display's rate, and only while something on it changes.
//
// A page an agent wrote is shown in a frame that may load nothing. Two ways
// of reaching another computer are not covered by that: a call between
// browsers, and a link that asks for a connection ahead of time. Relay uses
// neither, so both are off for the whole window.
static void relaySetUpWebView(void *nsWindowPtr) {
    if (!nsWindowPtr) {
        return;
    }
    NSWindow *win = (__bridge NSWindow *)nsWindowPtr;
    dispatch_async(dispatch_get_main_queue(), ^{
        WKWebView *web = relayFindWebView(win.contentView);
        WKPreferences *preferences = web.configuration.preferences;
        if (!preferences || ![WKPreferences respondsToSelector:@selector(_features)] ||
            ![preferences respondsToSelector:@selector(_setEnabled:forFeature:)]) {
            return;
        }
        for (id feature in [WKPreferences _features]) {
            id key = nil;
            @try {
                key = [feature valueForKey:@"key"];
            } @catch (__unused NSException *e) {
                continue;
            }
            if ([@[@"PreferPageRenderingUpdatesNear60FPSEnabled", @"PeerConnectionEnabled", @"LinkPreconnect"] containsObject:key]) {
                [preferences _setEnabled:NO forFeature:feature];
            }
        }
    });
}
*/
import "C"

import "github.com/wailsapp/wails/v3/pkg/application"

// setUpWebView lets the window's page draw as often as its display
// refreshes, up to 120 times a second on a ProMotion display, and turns off
// the ways out of a sealed page that its own policy does not cover.
func setUpWebView(window *application.WebviewWindow) {
	if window == nil {
		return
	}
	if native := window.NativeWindow(); native != nil {
		C.relaySetUpWebView(native)
	}
}
