package klog

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

func TestTapeStripsEscapes(t *testing.T) {
	tp := NewTape(0)
	tp.Write([]byte("\x1b[1;32mgreen\x1b[0m line\r\n\x1b]0;title\x07after osc\x1b]2;t\x1b\\ok\x1b7x\n"))
	if got, want := string(tp.Bytes()), "green line\nafter oscokx\n"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// Escapes and UTF-8 split anywhere across writes come out the same.
func TestTapeSplitWrites(t *testing.T) {
	in := []byte("gö \x1b[31mrød\x1b[0m 🐹 done\n")
	whole := NewTape(0)
	whole.Write(in)
	for cut := 1; cut < len(in); cut++ {
		tp := NewTape(0)
		tp.Write(in[:cut])
		tp.Write(in[cut:])
		if !bytes.Equal(tp.Bytes(), whole.Bytes()) {
			t.Fatalf("cut at %d: %q, want %q", cut, tp.Bytes(), whole.Bytes())
		}
	}
	if string(whole.Bytes()) != "gö rød 🐹 done\n" {
		t.Errorf("%q", whole.Bytes())
	}
}

func TestTapeInvalidUTF8(t *testing.T) {
	tp := NewTape(0)
	tp.Write([]byte{'a', 0xff, 'b', 0xc3, 'c', '\n'}) // a stray byte, a cut-short sequence
	got := tp.Bytes()
	if !utf8.Valid(got) || string(got) != "a�b�c\n" {
		t.Errorf("%q", got)
	}
}

func TestTapeFull(t *testing.T) {
	const size = 64 << 10
	tp := NewTape(size)                    // drops size/4 at a time
	line := strings.Repeat("é", 50) + "\n" // 101 bytes, 2-byte runes
	for range 4000 {
		tp.Write([]byte(line))
	}
	b := tp.Bytes()
	if len(b) > size || len(b) < size/2 {
		t.Errorf("kept %d bytes of a %d tape", len(b), size)
	}
	if !utf8.Valid(b) {
		t.Error("cut a character in half when dropping")
	}
	if tp.Total() != 4000*int64(len(line)) || tp.Dropped() != tp.Total()-int64(len(b)) {
		t.Errorf("total %d dropped %d kept %d", tp.Total(), tp.Dropped(), len(b))
	}
}

func TestTapeConcurrent(t *testing.T) {
	tp := NewTape(1 << 16)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 500 {
				tp.Write([]byte(strings.Repeat(string(rune('a'+i)), 30) + "\n"))
				if j%50 == 0 {
					tp.Bytes() // reads race with the writes
				}
			}
		}()
	}
	wg.Wait()
	if tp.Total() != 8*500*31 {
		t.Errorf("total %d", tp.Total())
	}
}
