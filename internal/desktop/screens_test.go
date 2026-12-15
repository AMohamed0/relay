package desktop

import (
	"bytes"
	"testing"
	"time"
)

func TestCoalesceGathersSmallChunksIntoOneBatch(t *testing.T) {
	chunks := make(chan []byte)
	var batches [][]byte
	done := make(chan struct{})
	go func() {
		coalesce(chunks, time.Hour, 1<<20, func(data []byte) bool {
			batches = append(batches, data)
			return true
		})
		close(done)
	}()
	for _, s := range []string{"a", "b", "c"} {
		chunks <- []byte(s)
	}
	close(chunks)
	<-done
	if len(batches) != 1 || string(batches[0]) != "abc" {
		t.Fatalf("batches = %q", batches)
	}
}

func TestCoalesceSendsAFullBatchAtOnce(t *testing.T) {
	chunks := make(chan []byte)
	var batches [][]byte
	done := make(chan struct{})
	go func() {
		coalesce(chunks, time.Hour, 4, func(data []byte) bool {
			batches = append(batches, data)
			return true
		})
		close(done)
	}()
	chunks <- []byte("ab")
	chunks <- []byte("cdef")
	chunks <- []byte("g")
	close(chunks)
	<-done
	if len(batches) != 2 || string(batches[0]) != "abcdef" || string(batches[1]) != "g" {
		t.Fatalf("batches = %q", batches)
	}
}

func TestCoalesceSendsWithinTheInterval(t *testing.T) {
	chunks := make(chan []byte)
	got := make(chan []byte, 1)
	done := make(chan struct{})
	go func() {
		coalesce(chunks, 5*time.Millisecond, 1<<20, func(data []byte) bool {
			got <- data
			return true
		})
		close(done)
	}()
	chunks <- []byte("slow")
	select {
	case data := <-got:
		if !bytes.Equal(data, []byte("slow")) {
			t.Fatalf("batch = %q", data)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a batch waited for more output than its interval")
	}
	close(chunks)
	<-done
}

func TestCoalesceStopsWhenTheWindowIsGone(t *testing.T) {
	chunks := make(chan []byte)
	calls := 0
	done := make(chan struct{})
	go func() {
		coalesce(chunks, time.Hour, 1, func([]byte) bool {
			calls++
			return false
		})
		close(done)
	}()
	chunks <- []byte("x")
	<-done
	if calls != 1 {
		t.Fatalf("emit called %d times after stopping", calls)
	}
}
