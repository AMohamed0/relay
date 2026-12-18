package chat

import (
	"bufio"
	"bytes"
	"io"
)

// Paste marks, as a terminal sends them around pasted text.
var (
	pasteStart = []byte("\x1b[200~")
	pasteEnd   = []byte("\x1b[201~")
)

// AskForPaste is what a program prints to have pasted text marked.
const AskForPaste = "\x1b[?2004h"

// Typed reads what Relay's core types into the host's terminal and calls
// send with each message. The core types a message as one paste and then
// submits it, so line breaks inside a paste are part of the message and the
// Return after it is what sends it. It returns when the terminal closes.
//
// Whatever is typed here is a message. Nothing typed can answer an ask.
func Typed(from io.Reader, send func(text string)) {
	in := bufio.NewReader(from)
	var message, pending []byte
	pasting := false
	for {
		b, err := in.ReadByte()
		if err != nil {
			return
		}
		pending = append(pending, b)
		mark := pasteStart
		if pasting {
			mark = pasteEnd
		}
		if bytes.HasPrefix(mark, pending) {
			if len(pending) == len(mark) {
				pasting, pending = !pasting, pending[:0]
			}
			continue
		}
		// Not a mark after all: the bytes held back are ordinary ones.
		// If the newest byte itself starts the mark (e.g. \x1b\x1b[201~), keep it
		// in pending so an immediately following mark is not missed.
		flush := pending
		var keep []byte
		if len(pending) > 1 && b == mark[0] {
			flush = pending[:len(pending)-1]
			keep = pending[len(pending)-1:]
		}
		for _, c := range flush {
			switch {
			case pasting:
				message = append(message, c)
			case c == '\r' || c == '\n':
				if text := string(bytes.TrimSpace(message)); text != "" {
					send(text)
				}
				message = message[:0]
			case c >= 0x20 || c == '\t':
				message = append(message, c)
			}
		}
		pending = append(pending[:0], keep...)
	}
}
