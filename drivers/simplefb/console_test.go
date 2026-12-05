package simplefb

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"godeep/drivers/xnufb"
)

func newTestConsole(t *testing.T, cols, rows int) *Console {
	t.Helper()
	cw, ch := face.Advance, face.Height
	w, h := cols*cw, rows*ch
	pix := make([]byte, w*h*4)
	fb := &Framebuffer{Pix: pix, Width: w, Height: h, Stride: w * 4, Format: X8R8G8B8}
	c, err := NewConsole(fb, 1)
	if err != nil {
		t.Fatal(err)
	}
	if c.styled || c.cols != cols || c.rows != rows {
		t.Fatalf("console %dx%d styled %v", c.cols, c.rows, c.styled)
	}
	return c
}

func visibleText(c *Console) string {
	var b strings.Builder
	for row := 0; row < c.rows; row++ {
		if row > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(strings.TrimRight(string(c.lines[c.top()+row]), " "))
	}
	return b.String()
}

func TestWriteScrollPathsAgree(t *testing.T) {
	var all strings.Builder
	for i := 0; i < 7; i++ {
		fmt.Fprintf(&all, "L%d\n", i)
	}
	bulk := newTestConsole(t, 12, 4)
	step := newTestConsole(t, 12, 4)
	if _, err := bulk.Write([]byte(all.String())); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		if _, err := step.Write([]byte(fmt.Sprintf("L%d\n", i))); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(bulk.fb.Pix, step.fb.Pix) {
		t.Fatal("one multi-line write and seven single-line writes drew different pixels")
	}
	if got, want := visibleText(bulk), "L4\nL5\nL6\n"; got != want {
		t.Fatalf("screen %q", got)
	}
	// L0 scrolled into history, still held.
	if strings.TrimRight(string(bulk.lines[0]), " ") != "L0" {
		t.Fatalf("history %q", string(bulk.lines[0]))
	}
}

func TestWritePaintsGlyph(t *testing.T) {
	c := newTestConsole(t, 8, 2)
	bg := c.fb.get(0, 0)
	if _, err := c.Write([]byte("A")); err != nil {
		t.Fatal(err)
	}
	painted := false
	for y := 0; y < c.ch; y++ {
		for x := 0; x < c.cw; x++ {
			if c.fb.get(x, y) != bg {
				painted = true
			}
		}
	}
	if !painted {
		t.Fatal("A left the first cell the background colour")
	}
	// The cursor sits on the cell after A and inverts it. Two cells over stays background.
	if c.fb.get(2*c.cw, 0) != bg {
		t.Fatal("a cell past the cursor was painted")
	}
}

func TestSyncCleansDrawnSpan(t *testing.T) {
	c := newTestConsole(t, 8, 3)
	c.fb.Sync()
	var calls [][2]int
	c.fb.Flush = func(off, n int) { calls = append(calls, [2]int{off, n}) }
	if _, err := c.Write([]byte("A")); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("flushes %v", calls)
	}
	off, n := calls[0][0], calls[0][1]
	rowBytes := c.ch * c.fb.Stride
	if off != 0 || n <= 0 || n >= rowBytes || off+n > len(c.fb.Pix) {
		t.Fatalf("span %d+%d, one row is %d, frame is %d", off, n, rowBytes, len(c.fb.Pix))
	}
}

func TestUseXNU30(t *testing.T) {
	w, h := 8, 4
	pix := make([]byte, w*h*4)
	f := &Framebuffer{Pix: pix, Width: w, Height: h, Stride: w * 4, Format: X2R10G10B10}
	expanded := f.RGB(0xff, 0, 0)
	enc, err := xnufb.Decode(xnufb.Pack(30, 0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	f.UseXNU(enc)
	got := f.RGB(0xff, 0, 0)
	if got == expanded || got != 0xff<<22 {
		t.Fatalf("xnu red %#x, simplefb would store %#x", got, expanded)
	}
	f.fillRect(0, 0, 1, 1, got)
	if f.get(0, 0) != got {
		t.Fatalf("stored %#x", f.get(0, 0))
	}
	r, g, b, _ := f.rgbaAt(0, 0).RGBA()
	if r>>8 != 0xff || g|b != 0 {
		t.Fatalf("decoded %#x %#x %#x", r, g, b)
	}
}

func TestFillRect10(t *testing.T) {
	w, h, stride := 17, 5, 17*4+8
	pix := make([]byte, stride*h)
	f := &Framebuffer{Pix: pix, Width: w, Height: h, Stride: stride, Format: X2R10G10B10}
	c := f.RGB(0x10, 0x20, 0x30)
	f.fillRect(1, 1, 16, 4, c)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			got := f.get(x, y)
			var want uint32
			if x >= 1 && x < 16 && y >= 1 && y < 4 {
				want = c
			}
			if got != want {
				t.Fatalf("%d,%d got %#x want %#x", x, y, got, want)
			}
		}
		// padding past the row stays zero
		for i := w * 4; i < stride; i++ {
			if pix[y*stride+i] != 0 {
				t.Fatalf("row %d padding byte %d is %#x", y, i, pix[y*stride+i])
			}
		}
	}
}
