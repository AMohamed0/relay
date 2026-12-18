//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework AVFoundation
#import <Foundation/Foundation.h>
#import <AVFoundation/AVFoundation.h>
#include <stdlib.h>

@interface RelaySoundPlayer : NSObject <AVAudioPlayerDelegate>
@property (nonatomic, strong) dispatch_queue_t queue;
@property (nonatomic, strong) AVAudioPlayer *player;
+ (instancetype)shared;
- (int)playPath:(NSString *)path volume:(float)volume;
@end

@implementation RelaySoundPlayer

+ (instancetype)shared {
    static RelaySoundPlayer *instance = nil;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        instance = [[RelaySoundPlayer alloc] init];
    });
    return instance;
}

- (instancetype)init {
    self = [super init];
    if (self) {
        _queue = dispatch_queue_create("com.amohamed0.relay.sound", DISPATCH_QUEUE_SERIAL);
    }
    return self;
}

- (int)playPath:(NSString *)path volume:(float)volume {
    __block int ok = 0;
    dispatch_sync(self.queue, ^{
        if (self.player) {
            [self.player stop];
            self.player.delegate = nil;
            self.player = nil;
        }
        NSURL *url = [NSURL fileURLWithPath:path];
        NSError *err = nil;
        AVAudioPlayer *p = [[AVAudioPlayer alloc] initWithContentsOfURL:url error:&err];
        if (!p || err) {
            return;
        }
        p.volume = volume;
        p.delegate = self;
        [p prepareToPlay];
        if ([p play]) {
            self.player = p;
            ok = 1;
        }
    });
    return ok;
}

- (void)audioPlayerDidFinishPlaying:(AVAudioPlayer *)player successfully:(BOOL)flag {
    (void)flag;
    dispatch_async(self.queue, ^{
        if (self.player == player) {
            self.player.delegate = nil;
            self.player = nil;
        }
    });
}

@end

static int relayPlaySound(const char *path, float volume) {
    @autoreleasepool {
        if (!path) return 0;
        NSString *p = [NSString stringWithUTF8String:path];
        return [[RelaySoundPlayer shared] playPath:p volume:volume];
    }
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

func playSoundFile(path string, volume float32) error {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	if C.relayPlaySound(cpath, C.float(volume)) == 0 {
		return errors.New("Relay could not play that audio file.")
	}
	return nil
}
