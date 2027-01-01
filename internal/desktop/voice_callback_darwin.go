//go:build darwin && cgo

package desktop

import "C"

import (
	"strconv"
	"sync"
)

var (
	voiceSinkMu sync.RWMutex
	voiceSink   func(voiceUpdate)
)

func setVoiceSink(fn func(voiceUpdate)) {
	voiceSinkMu.Lock()
	voiceSink = fn
	voiceSinkMu.Unlock()
}

//export relayVoiceCallback
func relayVoiceCallback(token C.int, kind C.int, text *C.char) {
	var msg string
	if text != nil {
		msg = C.GoString(text)
	}
	voiceSinkMu.RLock()
	fn := voiceSink
	voiceSinkMu.RUnlock()
	if fn == nil {
		return
	}
	update := voiceUpdate{token: int(token), kind: voiceUpdateKind(kind), text: msg}
	if update.kind == voiceLevel {
		update.level, _ = strconv.Atoi(msg)
	}
	fn(update)
}
