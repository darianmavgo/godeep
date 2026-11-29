package simplefb

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"
)

func newFB(w, h int, f Format) *Framebuffer {
	bpp := 4
	if f == R5G6B5 {
		bpp = 2
	}
	stride := w*bpp + 64 // padded rows, as real hardware often has
	return &Framebuffer{Pix: make([]byte, stride*h), Width: w, Height: h, Stride: stride, Format: f}
}

func lit(f *Framebuffer) (n int) {
	for y := 0; y < f.Height; y++ {
		for x := 0; x < f.Width; x++ {
			if f.rgbaAt(x, y).R > 0x80 {
				n++
			}
		}
	}
	return
}

func TestFormatsAndScroll(t *testing.T) {
	for _, form := range []Format{X8R8G8B8, X2R10G10B10, R5G6B5} {
		fb := newFB(320, 100, form)
		c, err := NewConsole(fb, 1)
		if err != nil {
			t.Fatal(err)
		}
		if lit(fb) != 0 {
			t.Fatalf("%s: screen not cleared", form)
		}
		fmt.Fprint(c, "godeep$ ps")
		if lit(fb) == 0 {
			t.Fatalf("%s: nothing drawn", form)
		}
		// fill and scroll well past the bottom; nothing may panic and the
		// last line must be visible
		_, rows := c.Size()
		for i := 0; i < rows*3; i++ {
			fmt.Fprintf(c, "line %d\n", i)
		}
		fmt.Fprint(c, "LAST")
		if c.row != rows-1 || lit(fb) == 0 {
			t.Fatalf("%s: scroll state row=%d", form, c.row)
		}
	}
	if _, err := NewConsole(&Framebuffer{Width: 10, Height: 10, Stride: 40, Format: "y8"}, 1); err == nil {
		t.Fatal("bad format accepted")
	}
}

func TestStyledTokyoNightConsole(t *testing.T) {
	for _, form := range []Format{X8R8G8B8, X2R10G10B10, R5G6B5} {
		fb := newFB(1024, 600, form)
		c, err := NewConsole(fb, 0)
		if err != nil {
			t.Fatal(err)
		}
		if !c.styled {
			t.Fatalf("%s: expected styled Tokyo Night mode", form)
		}
		fmt.Fprint(c, "\x1b[1;34mgodeep 0.1.0\x1b[0m \x1b[32mOK\x1b[0m \x1b[4munderline\x1b[0m \x1b[38;5;214m256\x1b[0m \x1b[38;2;122;162;247mrgb\x1b[0m\n")
		_, rows := c.Size()
		for i := 0; i < rows+10; i++ {
			fmt.Fprintf(c, "row %d\n", i)
		}
		if v := c.ScrollView(5); v != 5 {
			t.Fatalf("%s: scroll view=%d", form, v)
		}
		// Scroll back to live and verify pixels match full redraw.
		c.ScrollView(-5)
		c.mu.Lock()
		c.hidePointer()
		c.hideCursor()
		got := append([]byte(nil), fb.Pix...)
		c.paintChrome()
		c.redraw()
		want := append([]byte(nil), fb.Pix...)
		c.showCursor()
		c.showPointer()
		c.mu.Unlock()
		if string(got) != string(want) {
			t.Fatalf("%s: styled framebuffer differs from redraw after scroll", form)
		}
	}
}

// Render a sample screen to a PNG for eyeballing:
//
//	SIMPLEFB_PNG=/tmp/fb.png go test -run TestRenderPNG ./drivers/simplefb/
func TestRenderPNG(t *testing.T) {
	out := os.Getenv("SIMPLEFB_PNG")
	if out == "" {
		t.Skip("set SIMPLEFB_PNG to write a PNG")
	}
	fb := newFB(1280, 600, X2R10G10B10)
	c, _ := NewConsole(fb, 0)
	fmt.Fprint(c, strings.Join([]string{
		"\x1b[1;36mgodeep 0.1.0\x1b[0m (godeep/arm64, go1.27.4-X:simd, GOMAXPROCS=8)",
		"board: Parallels ARM Virtual Machine; 8 cores; \x1b[32m9.0 GB RAM (8.00 GB heap, 512 MB JIT)\x1b[0m",
		"\x1b[90m[     0.000] pstore: boot 1, no record of a previous boot\x1b[0m",
		"type 'help' for commands",
		"\x1b[1;34mgodeep$\x1b[0m ps",
		"\x1b[1mPID  PPID  NAME          STATE    UPTIME  GOROUTINES  GOROUTINE STATES\x1b[0m",
		"0    -     [kernel]      \x1b[32mrunning\x1b[0m  2.1s    6           4 chan receive, 2 select",
		"1    0     devmgr        \x1b[32mrunning\x1b[0m  2.1s    1           1 chan receive",
		"2    0     init          \x1b[32mrunning\x1b[0m  2.1s    1           1 select",
		"3    2     sh            \x1b[32mrunning\x1b[0m  2.1s    1           1 running",
		"\x1b[1;34mgodeep$\x1b[0m ",
	}, "\n"))
	img := image.NewRGBA(image.Rect(0, 0, fb.Width, fb.Height))
	for y := 0; y < fb.Height; y++ {
		for x := 0; x < fb.Width; x++ {
			img.SetRGBA(x, y, fb.rgbaAt(x, y))
		}
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	png.Encode(f, img)
}
