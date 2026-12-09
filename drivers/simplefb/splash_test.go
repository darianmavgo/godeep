package simplefb

import (
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
)

func near(a, b color.RGBA, d int) bool {
	ab := func(x, y uint8) bool { v := int(x) - int(y); return v >= -d && v <= d }
	return ab(a.R, b.R) && ab(a.G, b.G) && ab(a.B, b.B)
}

// TestSplashPicture: the bar fills to the step, in the blue-to-gold
// gradient, over the track; the rider and the logo are drawn. With
// SPLASH_PNG=file it writes the picture out to look at.
func TestSplashPicture(t *testing.T) {
	w, h := 1728, 1080 // the race detector makes every pixel slow; SPLASH_PNG: the Mac's size
	if os.Getenv("SPLASH_PNG") != "" {
		w, h = 3456, 2160
	}
	sp := newSplash(w, h)
	sp.progress(0.5, "Joining Wi-Fi")
	r := sp.bar
	mid := (r.Min.Y + r.Max.Y) / 2
	at := func(f float64) color.RGBA { return sp.img.RGBAAt(r.Min.X+int(f*float64(r.Dx())), mid) }
	if c := at(0.1); !near(c, mix(splashBlue, splashGold, 0.1), 6) {
		t.Errorf("fill at 10%% = %v", c)
	}
	if c := at(0.75); c != splashTrack {
		t.Errorf("past the head = %v, want the track", c)
	}
	if c := sp.img.RGBAAt(5, 5); c != splashBG {
		t.Errorf("corner %v", c)
	}
	logoInk := 0
	for y := sp.bar.Min.Y - 400*sp.s; y < sp.bar.Min.Y-100*sp.s; y++ {
		for x := w/2 - 80; x < w/2+80; x++ {
			if c := sp.img.RGBAAt(x, y); c.B > 0xa0 && c.G > 0xa0 && c.R < 0x40 {
				logoInk++ // the gopher's cyan
			}
		}
	}
	if logoInk < 1000 {
		t.Errorf("logo: %d cyan pixels", logoInk)
	}
	sp.progress(0.2, "") // never back
	if sp.base != 0.5 || sp.label != "Joining Wi-Fi" {
		t.Errorf("went back: %v %q", sp.base, sp.label)
	}
	if out := os.Getenv("SPLASH_PNG"); out != "" {
		f, _ := os.Create(out)
		png.Encode(f, sp.img)
		f.Close()
	}
}

// TestSplashTrickle: console lines move the bar a little, never more than
// 4% past the step, and a runtime fatal error is noticed even byte by byte.
func TestSplashTrickle(t *testing.T) {
	sp := newSplash(800, 600)
	sp.progress(0.3, "x")
	for range 100 {
		sp.wrote([]byte("a line\n"))
	}
	if sp.shown <= 0.3 || sp.shown > 0.34+1e-9 {
		t.Errorf("shown %v after 100 lines at step 0.3", sp.shown)
	}
	for _, b := range []byte("goroutine 1: fatal error: all goroutines are asleep") {
		if sp.wrote([]byte{b}) {
			return
		}
	}
	t.Error("fatal error not noticed")
}

// TestConsoleSplash: the splash hides the console's text without losing
// it; EndSplash puts the text back; a fatal error ends it by itself.
func TestConsoleSplash(t *testing.T) {
	for _, format := range []Format{X8R8G8B8, X2R10G10B10} {
		w, h := 640, 560
		fb := &Framebuffer{Pix: make([]byte, w*h*4), Width: w, Height: h, Stride: w * 4, Format: format}
		c, err := NewConsole(fb, 0)
		if err != nil {
			t.Fatal(err)
		}
		c.StartSplash()
		if !c.Splashing() || !strings.Contains(c.Status(), "boot screen") {
			t.Fatal("no splash")
		}
		// the gopher's cyan, in the logo's box (scale 1: 160 px)
		cyan := func() int {
			n := 0
			for y := h*58/100 - 150 - 80; y < h*58/100-150+80; y++ {
				for x := w/2 - 80; x < w/2+80; x++ {
					if c := fb.rgbaAt(x, y); c.B > 0xa0 && c.G > 0xa0 && c.R < 0x40 {
						n++
					}
				}
			}
			return n
		}
		if n := cyan(); n < 500 {
			t.Fatalf("%v: no logo on screen (%d cyan pixels)", format, n)
		}
		if got := fb.rgbaAt(3, 3); !near(got, splashBG, 4) {
			t.Fatalf("%v: screen corner %v, want the splash's", format, got)
		}
		c.Write([]byte("hello from the boot\n"))
		c.Progress(0.6, "Counting devices")
		if got := fb.rgbaAt(3, 3); !near(got, splashBG, 4) {
			t.Fatalf("text drew over the splash: %v", got)
		}
		c.EndSplash()
		if c.Splashing() {
			t.Fatal("still splashing")
		}
		if n := cyan(); n > 50 {
			t.Fatalf("%v: the logo is still on screen (%d cyan pixels)", format, n)
		}
		if !strings.Contains(c.SelectAll(), "hello from the boot") {
			t.Fatal("the text written during the splash is gone")
		}
		if format != X2R10G10B10 { // once is enough (each splash paints the whole screen)
			continue
		}
		c.StartSplash()
		c.Write([]byte("fatal error: out of memory\n"))
		if c.Splashing() {
			t.Fatal("a fatal error left the splash up")
		}
	}
}

// TestSplashHandover: a compositor's Suspend ends the splash and resumes
// later; DropSplash (the DCP case) leaves the console off screen until
// EndSplash.
func TestSplashHandover(t *testing.T) {
	w, h := 640, 560
	fb := &Framebuffer{Pix: make([]byte, w*h*4), Width: w, Height: h, Stride: w * 4, Format: X8R8G8B8}
	c, err := NewConsole(fb, 0)
	if err != nil {
		t.Fatal(err)
	}
	c.StartSplash()
	c.Suspend() // a compositor
	if c.Splashing() {
		t.Fatal("splash up under a compositor")
	}
	c.EndSplash() // init, after the desktop: the compositor owns the screen
	if c.screen == nil {
		t.Fatal("EndSplash took the screen from the compositor")
	}
	c.Resume() // the compositor is done
	c.StartSplash()
	c.DropSplash() // the DCP desktop
	if c.Splashing() || c.screen == nil {
		t.Fatal("DropSplash: want no splash, console still off screen")
	}
	c.Progress(0.9, "late") // nothing to draw
	c.EndSplash()
	if c.screen != nil {
		t.Fatal("EndSplash after DropSplash didn't give the console the screen back")
	}
}
