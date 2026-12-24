package lastwords

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

func say(w *words, s string) {
	for i := range len(s) {
		w.put(s[i])
	}
}

func TestWords(t *testing.T) {
	w := new(words)
	say(w, strings.Repeat("something else\n", 1000))
	if w.begin() {
		t.Error("nobody waits, but the others were to run on")
	}
	got := make(chan []byte, 1)
	go func() {
		b, err := w.wait(t.Context())
		if err != nil {
			t.Error(err)
		}
		got <- b
	}()
	for !w.waiting.Load() {
		time.Sleep(time.Millisecond)
	}
	say(w, "fatal error: sync: unlock of unlocked mutex\n")
	if !w.begin() || !w.begin() {
		t.Error("someone waits, but the others were to stop")
	}
	say(w, "goroutine 1 [running]:\n")
	select {
	case <-got:
		t.Error("the text came before it was finished")
	case <-time.After(3 * look):
	}
	w.done.Store(true)
	b := <-got
	if !bytes.HasSuffix(b, []byte("else\nfatal error: sync: unlock of unlocked mutex\ngoroutine 1 [running]:\n")) || len(b) > maxBefore+30 {
		t.Errorf("%d bytes, ending %q", len(b), b[max(0, len(b)-100):])
	}
}

func TestTooManyWords(t *testing.T) {
	w := new(words)
	w.waiting.Store(true)
	say(w, "fatal error: x\n")
	w.begin()
	say(w, strings.Repeat("y", maxText+100))
	w.done.Store(true)
	b, _ := w.wait(context.Background())
	if len(b) != maxText || !bytes.HasPrefix(b, []byte("fatal error: x\nyyy")) {
		t.Errorf("%d bytes, starting %q", len(b), b[:20])
	}
}

func TestNoWords(t *testing.T) {
	w := new(words)
	ctx, cancel := context.WithTimeout(t.Context(), 3*look)
	defer cancel()
	if _, err := w.wait(ctx); err == nil {
		t.Error("words from nobody")
	}
	if w.waiting.Load() {
		t.Error("still waiting")
	}
}
