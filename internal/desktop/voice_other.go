//go:build !darwin || !cgo

package desktop

import "errors"

type unsupportedVoice struct{}

func defaultVoiceBackend() voiceBackend { return unsupportedVoice{} }

func (unsupportedVoice) available() bool { return false }

func (unsupportedVoice) start(voiceAsk, func(voiceUpdate)) error {
	return errors.New("Native voice dictation is only available on macOS.")
}

func (unsupportedVoice) stop(int) {}

func microphone() string { return "" }
