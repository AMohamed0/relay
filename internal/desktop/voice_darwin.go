//go:build darwin && cgo

package desktop

// The Objective-C lives here and not in a .m file. A second package with
// one makes the linker warn that libobjc is named twice.

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework AVFoundation -framework Speech
#import <Foundation/Foundation.h>
#import <AVFoundation/AVFoundation.h>
#import <Speech/Speech.h>
#include <stdlib.h>

extern void relayVoiceCallback(int token, int kind, const char *text);

enum {
    RELAY_VOICE_READY   = 1,
    RELAY_VOICE_INTERIM = 2,
    RELAY_VOICE_FINAL   = 3,
    RELAY_VOICE_DONE    = 4,
    RELAY_VOICE_ERROR   = 5,
};

@interface RelayVoiceController : NSObject
@property (nonatomic, strong) dispatch_queue_t queue;
@property (nonatomic, assign) int activeToken;
@property (nonatomic, assign) int taskSeq;
@property (nonatomic, assign) BOOL stopping;
@property (nonatomic, strong) AVAudioEngine *engine;
@property (nonatomic, strong) SFSpeechRecognizer *recognizer;
@property (nonatomic, strong) SFSpeechAudioBufferRecognitionRequest *request;
@property (nonatomic, strong) SFSpeechRecognitionTask *task;
@property (nonatomic, strong) id configObserver;
+ (instancetype)shared;
- (void)startWithToken:(int)token locale:(NSString *)locale;
- (void)stopWithToken:(int)token;
@end

@implementation RelayVoiceController

+ (instancetype)shared {
    static RelayVoiceController *instance = nil;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        instance = [[RelayVoiceController alloc] init];
    });
    return instance;
}

- (instancetype)init {
    self = [super init];
    if (self) {
        _queue = dispatch_queue_create("com.amohamed0.relay.voice", DISPATCH_QUEUE_SERIAL);
    }
    return self;
}

- (void)stopEngineLocked {
    if (self.configObserver) {
        [[NSNotificationCenter defaultCenter] removeObserver:self.configObserver];
        self.configObserver = nil;
    }
    if (self.engine) {
        @try {
            if (self.engine.isRunning) {
                [self.engine stop];
            }
            [self.engine.inputNode removeTapOnBus:0];
        } @catch (NSException *exception) {
            (void)exception;
        }
        self.engine = nil;
    }
}

- (void)cleanupLocked {
    [self stopEngineLocked];
    if (self.request) {
        [self.request endAudio];
        self.request = nil;
    }
    if (self.task) {
        [self.task cancel];
        self.task = nil;
    }
    self.recognizer = nil;
}

- (void)failLocked:(int)token message:(NSString *)message {
    [self cleanupLocked];
    if (self.activeToken == token) {
        self.activeToken = 0;
        self.stopping = NO;
    }
    relayVoiceCallback(token, RELAY_VOICE_ERROR, message.UTF8String);
}

- (void)finishLocked:(int)token {
    [self cleanupLocked];
    if (self.activeToken == token) {
        self.activeToken = 0;
        self.stopping = NO;
    }
    relayVoiceCallback(token, RELAY_VOICE_DONE, "");
}

- (void)startWithToken:(int)token locale:(NSString *)locale {
    NSString *requestedLocale = [locale copy];
    dispatch_async(self.queue, ^{
        [self cleanupLocked];
        self.activeToken = token;
        self.stopping = NO;

        NSDictionary *info = [[NSBundle mainBundle] infoDictionary];
        if (!info[@"NSMicrophoneUsageDescription"] || !info[@"NSSpeechRecognitionUsageDescription"]) {
            [self failLocked:token message:@"Voice dictation requires running the Relay.app bundle with microphone and speech permissions."];
            return;
        }

        AVAuthorizationStatus micStatus = [AVCaptureDevice authorizationStatusForMediaType:AVMediaTypeAudio];
        if (micStatus == AVAuthorizationStatusDenied || micStatus == AVAuthorizationStatusRestricted) {
            [self failLocked:token message:@"Microphone access was denied. Allow Relay in System Settings -> Privacy & Security -> Microphone."];
            return;
        }
        if (micStatus == AVAuthorizationStatusNotDetermined) {
            [AVCaptureDevice requestAccessForMediaType:AVMediaTypeAudio completionHandler:^(BOOL granted) {
                dispatch_async(self.queue, ^{
                    if (self.activeToken != token || self.stopping) {
                        return;
                    }
                    if (!granted) {
                        [self failLocked:token message:@"Microphone access was denied. Allow Relay in System Settings -> Privacy & Security -> Microphone."];
                        return;
                    }
                    [self checkSpeechPermissionLocked:token locale:requestedLocale];
                });
            }];
            return;
        }
        [self checkSpeechPermissionLocked:token locale:requestedLocale];
    });
}

- (void)checkSpeechPermissionLocked:(int)token locale:(NSString *)locale {
    SFSpeechRecognizerAuthorizationStatus speechStatus = [SFSpeechRecognizer authorizationStatus];
    if (speechStatus == SFSpeechRecognizerAuthorizationStatusDenied || speechStatus == SFSpeechRecognizerAuthorizationStatusRestricted) {
        [self failLocked:token message:@"Speech Recognition access was denied. Allow Relay in System Settings -> Privacy & Security -> Speech Recognition."];
        return;
    }
    if (speechStatus == SFSpeechRecognizerAuthorizationStatusNotDetermined) {
        [SFSpeechRecognizer requestAuthorization:^(SFSpeechRecognizerAuthorizationStatus status) {
            dispatch_async(self.queue, ^{
                if (self.activeToken != token || self.stopping) {
                    return;
                }
                if (status != SFSpeechRecognizerAuthorizationStatusAuthorized) {
                    [self failLocked:token message:@"Speech Recognition access was denied. Allow Relay in System Settings -> Privacy & Security -> Speech Recognition."];
                    return;
                }
                [self beginRecognitionLocked:token locale:locale preferOnDevice:YES];
            });
        }];
        return;
    }
    [self beginRecognitionLocked:token locale:locale preferOnDevice:YES];
}

- (SFSpeechRecognizer *)recognizerForLocale:(NSString *)locale {
    SFSpeechRecognizer *recognizer = nil;
    if (locale.length > 0) {
        NSLocale *loc = [NSLocale localeWithLocaleIdentifier:locale];
        if (loc) {
            recognizer = [[SFSpeechRecognizer alloc] initWithLocale:loc];
        }
    }
    if (!recognizer) {
        recognizer = [[SFSpeechRecognizer alloc] init];
    }
    if (!recognizer) {
        recognizer = [[SFSpeechRecognizer alloc] initWithLocale:[NSLocale localeWithLocaleIdentifier:@"en-US"]];
    }
    return recognizer;
}

- (void)beginRecognitionLocked:(int)token locale:(NSString *)locale preferOnDevice:(BOOL)preferOnDevice {
    SFSpeechRecognizer *recognizer = [self recognizerForLocale:locale];
    if (!recognizer || !recognizer.isAvailable) {
        [self failLocked:token message:@"Speech recognition is not available right now. Check Dictation in System Settings -> Keyboard."];
        return;
    }

    SFSpeechAudioBufferRecognitionRequest *request = [[SFSpeechAudioBufferRecognitionRequest alloc] init];
    request.shouldReportPartialResults = YES;
    request.taskHint = SFSpeechRecognitionTaskHintDictation;
    request.addsPunctuation = YES;
    BOOL onDevice = NO;
    if (preferOnDevice && recognizer.supportsOnDeviceRecognition) {
        request.requiresOnDeviceRecognition = YES;
        onDevice = YES;
    }

    AVAudioEngine *engine = [[AVAudioEngine alloc] init];
    @try {
        AVAudioInputNode *input = engine.inputNode;
        AVAudioFormat *format = [input outputFormatForBus:0];
        if (!format || format.sampleRate <= 0 || format.channelCount == 0) {
            [self failLocked:token message:@"No microphone input is available. Check your input device in System Settings -> Sound."];
            return;
        }
        [input installTapOnBus:0 bufferSize:1024 format:format block:^(AVAudioPCMBuffer *buffer, AVAudioTime *when) {
            (void)when;
            [request appendAudioPCMBuffer:buffer];
        }];
        [engine prepare];
        NSError *startErr = nil;
        if (![engine startAndReturnError:&startErr]) {
            [input removeTapOnBus:0];
            [self failLocked:token message:@"Could not start the microphone. Check your audio input in System Settings -> Sound."];
            return;
        }
    } @catch (NSException *exception) {
        (void)exception;
        @try {
            if (engine.isRunning) {
                [engine stop];
            }
            [engine.inputNode removeTapOnBus:0];
        } @catch (NSException *ignored) {
            (void)ignored;
        }
        [self failLocked:token message:@"Could not start the microphone. Check your audio input in System Settings -> Sound."];
        return;
    }

    self.recognizer = recognizer;
    self.request = request;
    self.engine = engine;

    __weak RelayVoiceController *weakSelf = self;
    self.configObserver = [[NSNotificationCenter defaultCenter]
        addObserverForName:AVAudioEngineConfigurationChangeNotification
                    object:engine
                     queue:nil
                usingBlock:^(NSNotification *note) {
                    (void)note;
                    RelayVoiceController *strongSelf = weakSelf;
                    if (!strongSelf) {
                        return;
                    }
                    [strongSelf stopWithToken:token];
                }];

    __block BOOL receivedAnyResult = NO;
    int seq = ++self.taskSeq;
    self.task = [recognizer recognitionTaskWithRequest:request resultHandler:^(SFSpeechRecognitionResult *result, NSError *error) {
        RelayVoiceController *strongSelf = weakSelf;
        if (!strongSelf) {
            return;
        }
        dispatch_async(strongSelf.queue, ^{
            if (strongSelf.activeToken != token || strongSelf.taskSeq != seq) {
                return;
            }
            if (result) {
                NSString *text = result.bestTranscription.formattedString ?: @"";
                if (text.length > 0) {
                    receivedAnyResult = YES;
                }
                if (result.isFinal) {
                    relayVoiceCallback(token, RELAY_VOICE_FINAL, text.UTF8String);
                    [strongSelf finishLocked:token];
                    return;
                }
                relayVoiceCallback(token, RELAY_VOICE_INTERIM, text.UTF8String);
            }
            if (error) {
                if (onDevice && !receivedAnyResult && !strongSelf.stopping) {
                    [strongSelf cleanupLocked];
                    [strongSelf beginRecognitionLocked:token locale:locale preferOnDevice:NO];
                    return;
                }
                if (strongSelf.stopping) {
                    [strongSelf finishLocked:token];
                    return;
                }
                // Ignore benign cancellation or silence-timeout codes from Speech.framework.
                if ([error.domain isEqualToString:@"kAFAssistantErrorDomain"] && (error.code == 216 || error.code == 1110)) {
                    [strongSelf finishLocked:token];
                    return;
                }
                NSString *msg = error.localizedDescription ?: @"Voice dictation stopped unexpectedly.";
                [strongSelf failLocked:token message:msg];
            }
        });
    }];

    relayVoiceCallback(token, RELAY_VOICE_READY, "");
}

- (void)stopWithToken:(int)token {
    dispatch_async(self.queue, ^{
        if (self.activeToken == 0 || (token != 0 && self.activeToken != token)) {
            return;
        }
        int current = self.activeToken;
        self.stopping = YES;
        [self stopEngineLocked];
        if (self.request && self.task) {
            [self.request endAudio];
            [self.task finish];
            dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(600 * NSEC_PER_MSEC)), self.queue, ^{
                if (self.activeToken == current) {
                    [self finishLocked:current];
                }
            });
        } else {
            [self finishLocked:current];
        }
    });
}

@end

static void relayVoiceStart(int token, const char *locale) {
    @autoreleasepool {
        NSString *loc = locale ? [NSString stringWithUTF8String:locale] : @"";
        [[RelayVoiceController shared] startWithToken:token locale:loc];
    }
}

static void relayVoiceStop(int token) {
    @autoreleasepool {
        [[RelayVoiceController shared] stopWithToken:token];
    }
}
*/
import "C"

import "unsafe"

type darwinVoice struct{}

func defaultVoiceBackend() voiceBackend { return darwinVoice{} }

func (darwinVoice) available() bool { return true }

func (darwinVoice) start(token int, locale string, emit func(voiceUpdate)) error {
	setVoiceSink(emit)
	loc := C.CString(locale)
	defer C.free(unsafe.Pointer(loc))
	C.relayVoiceStart(C.int(token), loc)
	return nil
}

func (darwinVoice) stop(token int) {
	C.relayVoiceStop(C.int(token))
}
