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
    RELAY_VOICE_LEVEL   = 6,
};

// relayVoiceLevel is how loud a piece of sound is, from 0 to 8, over the 40
// decibels below full that speech near a microphone spans.
static int relayVoiceLevel(AVAudioPCMBuffer *buffer) {
    if (!buffer.floatChannelData || buffer.frameLength == 0) {
        return 0;
    }
    float sum = 0;
    for (AVAudioFrameCount i = 0; i < buffer.frameLength; i++) {
        float v = buffer.floatChannelData[0][i * buffer.stride];
        sum += v * v;
    }
    float level = (20 * log10f(sqrtf(sum / buffer.frameLength) + 1e-7f) + 50) / 40 * 8;
    return (int)MIN(8, MAX(0, level));
}

// Words of the trade that a recognizer for everyday speech would not expect.
static NSArray<NSString *> *relayVoiceWords(void) {
    return @[
        @"Claude Code", @"Codex", @"Antigravity", @"Relay", @"worktree", @"rebase", @"repo", @"commit", @"pull request", @"GitHub", @"GitLab",
        @"TypeScript", @"JavaScript", @"Golang", @"Python", @"Rust", @"Swift", @"React", @"useEffect", @"useState", @"Next.js", @"Node.js", @"npm", @"pnpm", @"Vite", @"Vitest", @"ESLint",
        @"golangci-lint", @"Makefile", @"Dockerfile", @"Docker", @"Kubernetes", @"kubectl", @"Terraform", @"Helm", @"Postgres", @"SQLite", @"Redis", @"SQL",
        @"JSON", @"YAML", @"CSS", @"HTML", @"regex", @"OAuth", @"JWT", @"API", @"CLI", @"SDK", @"MCP", @"URL", @"UUID", @"stdin", @"stdout", @"async", @"await", @"goroutine", @"mutex",
        @"linter", @"refactor", @"regression test", @"localhost", @"webhook", @"frontend", @"backend", @"middleware", @"README", @"env", @"sudo", @"Bash", @"zsh",
    ];
}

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
                [self beginRecognitionLocked:token locale:locale onDevice:NO];
            });
        }];
        return;
    }
    [self beginRecognitionLocked:token locale:locale onDevice:NO];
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

- (void)beginRecognitionLocked:(int)token locale:(NSString *)locale onDevice:(BOOL)onDevice {
    SFSpeechRecognizer *recognizer = [self recognizerForLocale:locale];
    // The model on the Mac works without a network and mishears more, so it is
    // used only when Apple's own service cannot be.
    if (recognizer && !recognizer.isAvailable && recognizer.supportsOnDeviceRecognition) {
        onDevice = YES;
    }
    if (!recognizer || (!recognizer.isAvailable && !onDevice)) {
        [self failLocked:token message:@"Speech recognition is not available right now. Check Dictation in System Settings -> Keyboard."];
        return;
    }

    SFSpeechAudioBufferRecognitionRequest *request = [[SFSpeechAudioBufferRecognitionRequest alloc] init];
    request.shouldReportPartialResults = YES;
    request.taskHint = SFSpeechRecognitionTaskHintDictation;
    request.addsPunctuation = YES;
    request.requiresOnDeviceRecognition = onDevice;
    request.contextualStrings = relayVoiceWords();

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
            char level[2] = {(char)('0' + relayVoiceLevel(buffer)), 0};
            relayVoiceCallback(token, RELAY_VOICE_LEVEL, level);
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
                if (!onDevice && recognizer.supportsOnDeviceRecognition && !receivedAnyResult && !strongSelf.stopping) {
                    [strongSelf cleanupLocked];
                    [strongSelf beginRecognitionLocked:token locale:locale onDevice:YES];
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

// Claude Code listens as a part of Relay, so macOS has it ask as Relay.
static int relayVoiceMicrophone(void) {
    @autoreleasepool {
        if (![[NSBundle mainBundle] infoDictionary][@"NSMicrophoneUsageDescription"]) {
            return 2;
        }
        AVAuthorizationStatus status = [AVCaptureDevice authorizationStatusForMediaType:AVMediaTypeAudio];
        if (status == AVAuthorizationStatusNotDetermined) {
            dispatch_semaphore_t answered = dispatch_semaphore_create(0);
            __block BOOL allowed = NO;
            [AVCaptureDevice requestAccessForMediaType:AVMediaTypeAudio completionHandler:^(BOOL granted) {
                allowed = granted;
                dispatch_semaphore_signal(answered);
            }];
            dispatch_semaphore_wait(answered, DISPATCH_TIME_FOREVER);
            return allowed ? 0 : 1;
        }
        return status == AVAuthorizationStatusAuthorized ? 0 : 1;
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

// microphone asks for the microphone the first time, and waits for the answer.
// It says what is wrong when Relay may not use it.
func microphone() string {
	switch C.relayVoiceMicrophone() {
	case 0:
		return ""
	case 1:
		return "Microphone access was denied. Allow Relay in System Settings -> Privacy & Security -> Microphone."
	default:
		return "Voice dictation requires running the Relay.app bundle with microphone and speech permissions."
	}
}

func (darwinVoice) start(ask voiceAsk, emit func(voiceUpdate)) error {
	setVoiceSink(emit)
	loc := C.CString(ask.locale)
	defer C.free(unsafe.Pointer(loc))
	C.relayVoiceStart(C.int(ask.token), loc)
	return nil
}

func (darwinVoice) stop(token int) {
	C.relayVoiceStop(C.int(token))
}
