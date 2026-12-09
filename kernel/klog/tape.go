package klog

import (
	"sync"
	"unicode/utf8"
)

// TapeSize is the console tape's size: everything a boot prints, kept in
// memory until logd can write it to disk (godeep/console.txt).
const TapeSize = 32 << 20

// tapeDrop is how much the tape drops from its front at once when full,
// so a full tape costs one copy per tapeDrop bytes, not one per line.
const tapeDrop = 1 << 20

// Tape records what is printed on the console as plain UTF-8 text: ANSI
// escape sequences and carriage returns are left out, invalid UTF-8 becomes
// U+FFFD, and when it is full the oldest text goes. It grows as it is
// written (nothing is allocated up front). Safe for concurrent use.
type Tape struct {
	mu      sync.Mutex
	max     int
	drop    int // bytes dropped at once when full (tapeDrop; tests use less)
	buf     []byte
	dropped int64

	esc     int    // 0 text, 1 after ESC, 2 in CSI, 3 in OSC, 4 ESC in OSC
	partial []byte // the start of a UTF-8 sequence split across writes
}

// NewTape returns a tape of at most max bytes (0: TapeSize).
func NewTape(max int) *Tape {
	if max <= 0 {
		max = TapeSize
	}
	return &Tape{max: max, drop: min(tapeDrop, max/4+1)}
}

// Write records p. It never fails.
func (t *Tape) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]byte, 0, len(p)+len(t.partial))
	for _, c := range p {
		switch t.esc {
		case 1:
			switch c {
			case '[':
				t.esc = 2
			case ']':
				t.esc = 3
			default:
				t.esc = 0 // a two-byte escape (ESC 7, ESC c, ...)
			}
			continue
		case 2:
			if c >= 0x40 && c <= 0x7e { // CSI's final byte
				t.esc = 0
			}
			continue
		case 3:
			switch c {
			case 0x07:
				t.esc = 0
			case 0x1b:
				t.esc = 4
			}
			continue
		case 4: // ESC \ ends an OSC
			t.esc = 0
			continue
		}
		switch {
		case c == 0x1b:
			out = t.endPartial(out)
			t.esc = 1
		case c == '\r':
		case c < 0x80:
			out = append(t.endPartial(out), c)
		default:
			if utf8.RuneStart(c) {
				out = t.endPartial(out)
			}
			t.partial = append(t.partial, c)
			if utf8.FullRune(t.partial) {
				if r, n := utf8.DecodeRune(t.partial); r == utf8.RuneError && n <= 1 {
					out = utf8.AppendRune(out, utf8.RuneError)
				} else {
					out = append(out, t.partial[:n]...)
				}
				t.partial = t.partial[:0]
			}
		}
	}
	t.add(out)
	return len(p), nil
}

// endPartial ends a UTF-8 sequence that was cut short: U+FFFD for it.
func (t *Tape) endPartial(out []byte) []byte {
	if len(t.partial) == 0 {
		return out
	}
	t.partial = t.partial[:0]
	return utf8.AppendRune(out, utf8.RuneError)
}

func (t *Tape) add(b []byte) {
	if len(b) == 0 {
		return
	}
	if len(b) > t.max {
		b = b[len(b)-t.max:]
	}
	if len(t.buf)+len(b) > t.max {
		drop := min(len(t.buf), max(t.drop, len(t.buf)+len(b)-t.max))
		// keep whole characters: start at a rune boundary
		for drop < len(t.buf) && !utf8.RuneStart(t.buf[drop]) {
			drop++
		}
		t.dropped += int64(drop)
		t.buf = append(t.buf[:0], t.buf[drop:]...)
	}
	t.buf = append(t.buf, b...)
}

// Bytes is a copy of the text kept.
func (t *Tape) Bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]byte(nil), t.buf...)
}

// Total is every byte ever recorded, the dropped ones included: it changes
// whenever something new is written.
func (t *Tape) Total() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.dropped + int64(len(t.buf))
}

// Dropped is how many bytes went from the front to make room.
func (t *Tape) Dropped() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.dropped
}
