package chat

import "testing"

func BenchmarkHostAppendStreaming(b *testing.B) {
	chunk := "token chunk text "
	b.ReportAllocs()
	for range b.N {
		h := &Host{}
		h.Put(Item{ID: "reply-1", Kind: KindText, Text: ""})
		for range 2000 {
			h.Append("reply-1", chunk)
		}
		h.Finish("reply-1")
	}
}
