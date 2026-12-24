package sh

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/kernel/tty"
	"godeep/kernel/vt"
	"godeep/kernel/wm"
)

// typist is a terminal of w by h pixels: its line editor, its screen and its
// painter, with the pixels in plain memory.
type typist struct {
	t      testing.TB
	tp     termPaint
	in     chan byte
	screen *vt.Term
}

func newTypist(t testing.TB, w, h int) *typist {
	sheet, err := wm.Style(defaultStyle)
	if err != nil {
		t.Fatal(err)
	}
	st, err := newStyle(deskLook{sheet: sheet}, 2, 100)
	if err != nil {
		t.Fatal(err)
	}
	y := &typist{t: t, in: make(chan byte, 64)}
	y.tp = termPaint{dk: &desktop{}, st: st, pix: make([]byte, 4*w*h), stride: 4 * w, curY: -1}
	y.screen = vt.New((w-2*st.pad)/st.mono.Advance, (h-2*st.pad)/st.mono.Height)
	line := tty.New(y.in, y.screen, true)
	t.Cleanup(line.Close)
	go func() {
		for {
			if _, err := line.ReadLine(context.Background()); err != nil {
				return
			}
		}
	}()
	for i := range 20 {
		fmt.Fprintf(y.screen, "%d: some output that was here before\r\n", i)
	}
	fmt.Fprint(y.screen, "$ ")
	<-y.screen.Changed()
	y.draw()
	return y
}

func (y *typist) draw() image.Rectangle {
	var r image.Rectangle
	y.screen.View(0, func(s vt.Screen) { r = y.tp.draw(s, false, image.Point{}, image.Point{}) })
	return r
}

// key types b and draws until the screen settles: how many frames showed
// something, and the rows they drew.
func (y *typist) key(b byte) (frames, rows int) {
	y.in <- b
	settle := time.After(5 * time.Second)
	for {
		select {
		case <-y.screen.Changed():
			y.draw()
			frames, rows = frames+1, rows+y.tp.rows
			settle = time.After(20 * time.Millisecond)
		case <-settle:
			return frames, rows
		}
	}
}

// One key is one frame of one row: at the end of a line and inside it, typed
// and taken back.
func TestOneKeyDrawsOneRowOnce(t *testing.T) {
	y := newTypist(t, 1200, 800)
	for _, k := range []byte("ab c\x02\x02x\x7f") { // ^B goes left
		if frames, rows := y.key(k); frames != 1 || rows != 1 {
			t.Errorf("key %q: %d frames, %d rows", k, frames, rows)
		}
	}
}

// What the painter leaves alone is as a full draw has it.
func TestTermPaintLikeAFullDraw(t *testing.T) {
	y := newTypist(t, 1200, 800)
	for i, s := range []string{
		"x", "\b \b", "\r\n", "\x1b[5;9H", "\x1b[?25l", "\x1b[2;3Hq", "\x1b[?25h", "\x1b[H", "\x1b[7mrev\x1b[0m",
		"\x1b[2J\x1b[H", "NAME  SIZE  KIND\r\n----  ----  ----\r\na     1     x\r\nb     2     y\r\n$ ", "l",
		strings.Repeat("line\r\n", 60),
	} {
		fmt.Fprint(y.screen, s)
		y.draw()
		got := slices.Clone(y.tp.pix)
		y.screen.Invalidate()
		y.draw()
		if !bytes.Equal(got, y.tp.pix) {
			t.Fatalf("step %d (%q) left other pixels than a full draw", i, s)
		}
	}
}

// BenchmarkTermKey is a key's way from the terminal's input to its pixels, on
// the Mac's screen.
func BenchmarkTermKey(b *testing.B) {
	y := newTypist(b, 3456, 2160)
	keys := []byte("a\x7f")
	for i := 0; b.Loop(); i++ {
		y.in <- keys[i%2]
		<-y.screen.Changed()
		y.draw()
	}
}

// BenchmarkTermFull is the whole window, as after a scroll.
func BenchmarkTermFull(b *testing.B) {
	y := newTypist(b, 3456, 2160)
	for b.Loop() {
		y.screen.Invalidate()
		y.draw()
	}
}
