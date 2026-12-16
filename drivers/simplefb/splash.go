package simplefb

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/draw"

	"godeep/kernel/font"
)

// The boot screen: while godeep boots, the screen shows its logo and a
// progress bar instead of the console's text. The console keeps writing,
// off screen (Suspend), so nothing is lost: the text comes back when the
// boot ends without a desktop (EndSplash), and it is all in the console
// tape (klog.Tape, godeep/console.txt). A compositor taking the screen
// (the desktop) ends the splash; a runtime "fatal error" ends it too, so a
// dying boot shows why.
//
// The picture is drawn into an RGBA image (pure drawing, tested on the
// host) and copied to the framebuffer in its own pixel format: the whole
// screen once, then only the bar and its label as the boot goes on.

// logo.png is the logo at 320 px, made by tools/mklogo (make logo).
//
//go:embed logo.png
var splashLogoPNG []byte

var splashLogo = sync.OnceValue(func() *image.NRGBA {
	img, err := png.Decode(bytes.NewReader(splashLogoPNG))
	if err != nil {
		return nil
	}
	n := image.NewNRGBA(img.Bounds())
	draw.Draw(n, n.Bounds(), img, img.Bounds().Min, draw.Src)
	return n
})

// Colors: Tokyo Night, and the logo's own Go blue and mane gold for the bar.
var (
	splashBG    = color.RGBA{0x1a, 0x1b, 0x26, 0xff}
	splashGlow  = color.RGBA{0x24, 0x3b, 0x6b, 0xff}
	splashTrack = color.RGBA{0x24, 0x28, 0x3b, 0xff}
	splashFG    = color.RGBA{0xc0, 0xca, 0xf5, 0xff}
	splashMuted = color.RGBA{0x56, 0x5f, 0x89, 0xff}
	splashBlue  = color.RGBA{0x00, 0xad, 0xd8, 0xff}
	splashGold  = color.RGBA{0xd4, 0xa0, 0x3c, 0xff}
)

// splashEvery is how often console output may repaint the bar.
const splashEvery = 100 * time.Millisecond

// splash is the boot screen's state and picture.
type splash struct {
	img   *image.RGBA
	s     int // scale: 1 up to 1080 rows, 2 on the Mac's panel
	base  float64
	shown float64 // base plus a trickle from console lines, below the next step
	label string
	ticks int // console writes seen: the rider gopher hops with them
	tail  []byte
	drawn time.Time // when the bar was last painted for console output

	logo, rider *image.NRGBA
	title, text *font.Face
	bar         image.Rectangle // the track
	under       image.Rectangle // the bar, the rider above it and the label below
}

func newSplash(w, h int) *splash {
	sp := &splash{img: image.NewRGBA(image.Rect(0, 0, w, h)), s: max(1, (h+1079)/1080), label: "Waking the gopher"}
	s := sp.s
	if l := splashLogo(); l != nil {
		sp.logo = scaleNRGBA(l, 160*s)
		sp.rider = scaleNRGBA(l, 30*s)
	}
	sp.title, _ = font.UI(float64(44 * s))
	sp.text, _ = font.UI(float64(15 * s))
	bw := min(640*s, w*6/10)
	cy := h*58/100 + 100*s // under the tagline, clear of it
	sp.bar = image.Rect((w-bw)/2, cy, (w+bw)/2, cy+12*s)
	sp.under = image.Rect(sp.bar.Min.X-40*s, sp.bar.Min.Y-44*s, sp.bar.Max.X+40*s, sp.bar.Max.Y+40*s)
	sp.paintAll()
	return sp
}

// progress sets the step: frac only moves forward.
func (sp *splash) progress(frac float64, label string) {
	frac = math.Min(1, math.Max(frac, sp.base))
	sp.base = frac
	sp.shown = math.Max(sp.shown, frac)
	if label != "" {
		sp.label = label
	}
	sp.paintBar()
}

// wrote notes console output: the bar creeps on (at most 4% past the last
// step) and the rider hops. It reports a runtime fatal error.
func (sp *splash) wrote(p []byte) (fatal bool) {
	sp.tail = append(sp.tail, p...)
	if len(sp.tail) > 64 {
		sp.tail = sp.tail[len(sp.tail)-64:]
	}
	if bytes.Contains(sp.tail, []byte("fatal error:")) {
		return true
	}
	if n := bytes.Count(p, []byte{'\n'}); n > 0 {
		sp.ticks += n
		sp.shown = math.Min(sp.base+0.04, sp.shown+0.002*float64(n))
	}
	return false
}

// paintAll draws the whole screen.
func (sp *splash) paintAll() {
	b := sp.img.Bounds()
	w, h, s := b.Dx(), b.Dy(), sp.s
	draw.Draw(sp.img, b, image.NewUniform(splashBG), image.Point{}, draw.Src)
	// a soft glow behind the logo
	cx, cy := w/2, h*58/100-150*s
	glow(sp.img, cx, cy, 260*s, splashGlow)
	if sp.logo != nil {
		lb := sp.logo.Bounds()
		at := image.Pt(cx-lb.Dx()/2, cy-lb.Dy()/2)
		draw.Draw(sp.img, lb.Add(at), sp.logo, image.Point{}, draw.Over)
	}
	if sp.title != nil {
		t := "godeep"
		text(sp.img, sp.title, cx-sp.title.Width(t)/2, cy+100*s, t, splashFG)
	}
	if sp.text != nil {
		t := "Go, all the way down"
		text(sp.img, sp.text, cx-sp.text.Width(t)/2, cy+160*s, t, splashMuted)
	}
	sp.paintBar()
}

// paintBar draws the track, its fill, the rider at the fill's head, and the
// step and percentage under it.
func (sp *splash) paintBar() {
	s := sp.s
	draw.Draw(sp.img, sp.under, image.NewUniform(splashBG), image.Point{}, draw.Src)
	r := sp.bar
	roundRect(sp.img, r, r.Dy()/2, func(int) color.RGBA { return splashTrack })
	head := r.Min.X + int(math.Round(sp.shown*float64(r.Dx())))
	if head > r.Min.X+r.Dy()/2 {
		fill := image.Rect(r.Min.X, r.Min.Y, head, r.Max.Y)
		roundRect(sp.img, fill, r.Dy()/2, func(x int) color.RGBA {
			return mix(splashBlue, splashGold, float64(x-r.Min.X)/float64(r.Dx()))
		})
	}
	if sp.rider != nil {
		rb := sp.rider.Bounds()
		hop := 0
		if sp.ticks%2 == 1 {
			hop = 3 * s
		}
		at := image.Pt(min(max(head, r.Min.X+rb.Dx()/2), r.Max.X-rb.Dx()/2)-rb.Dx()/2, r.Min.Y-rb.Dy()-4*s-hop)
		draw.Draw(sp.img, rb.Add(at), sp.rider, image.Point{}, draw.Over)
	}
	if sp.text != nil {
		y := r.Max.Y + 12*s
		text(sp.img, sp.text, r.Min.X, y, sp.label+dots(sp.ticks), splashMuted)
		pct := fmt.Sprintf("%d%%", int(sp.shown*100+0.5))
		text(sp.img, sp.text, r.Max.X-sp.text.Width(pct), y, pct, splashFG)
	}
}

// dots is the step's ellipsis, growing with the console's lines.
func dots(ticks int) string { return strings.Repeat(".", 1+ticks%3) }

// scaled caches the logo at each size asked for (read-only once made).
var scaled sync.Map // int -> *image.NRGBA

func scaleNRGBA(src *image.NRGBA, px int) *image.NRGBA {
	if v, ok := scaled.Load(px); ok {
		return v.(*image.NRGBA)
	}
	dst := image.NewNRGBA(image.Rect(0, 0, px, px))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	v, _ := scaled.LoadOrStore(px, dst)
	return v.(*image.NRGBA)
}

func mix(a, b color.RGBA, t float64) color.RGBA {
	t = math.Min(1, math.Max(0, t))
	l := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t + 0.5) }
	return color.RGBA{l(a.R, b.R), l(a.G, b.G), l(a.B, b.B), 0xff}
}

// over blends c over the pixel at (x, y) with coverage a (0..1).
func over(img *image.RGBA, x, y int, c color.RGBA, a float64) {
	if a <= 0 || !image.Pt(x, y).In(img.Rect) {
		return
	}
	a = math.Min(1, a)
	i := img.PixOffset(x, y)
	p := img.Pix[i : i+3 : i+3]
	p[0] = uint8(float64(p[0]) + (float64(c.R)-float64(p[0]))*a + 0.5)
	p[1] = uint8(float64(p[1]) + (float64(c.G)-float64(p[1]))*a + 0.5)
	p[2] = uint8(float64(p[2]) + (float64(c.B)-float64(p[2]))*a + 0.5)
	img.Pix[i+3] = 0xff
}

// roundRect fills r with rounded ends (radius rad), anti-aliased; col
// gives the color by column.
func roundRect(img *image.RGBA, r image.Rectangle, rad int, col func(x int) color.RGBA) {
	fr := float64(rad)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			cx := math.Min(math.Max(px, float64(r.Min.X)+fr), float64(r.Max.X)-fr)
			cy := math.Min(math.Max(py, float64(r.Min.Y)+fr), float64(r.Max.Y)-fr)
			d := math.Hypot(px-cx, py-cy)
			over(img, x, y, col(x), fr-d+0.5)
		}
	}
}

// glow is a soft disc of c fading out to radius rad.
func glow(img *image.RGBA, cx, cy, rad int, c color.RGBA) {
	for y := cy - rad; y < cy+rad; y++ {
		for x := cx - rad; x < cx+rad; x++ {
			d := math.Hypot(float64(x-cx), float64(y-cy)) / float64(rad)
			if d < 1 {
				over(img, x, y, c, (1-d)*(1-d)*0.8)
			}
		}
	}
}

// text draws s with its line's top at (x, y).
func text(img *image.RGBA, f *font.Face, x, y int, s string, c color.RGBA) {
	for _, r := range s {
		mask, off, adv := f.Raster(r, font.Regular)
		if mask != nil {
			at := image.Pt(x, y+f.Ascent).Add(off)
			mb := mask.Bounds()
			for my := mb.Min.Y; my < mb.Max.Y; my++ {
				for mx := mb.Min.X; mx < mb.Max.X; mx++ {
					if a := mask.AlphaAt(mx, my).A; a > 0 {
						over(img, at.X+mx-mb.Min.X, at.Y+my-mb.Min.Y, c, float64(a)/255)
					}
				}
			}
		}
		x += adv
	}
}

// --- the Console's side ---

// StartSplash puts the boot screen up: the console goes on writing off
// screen. Not while a compositor has the screen.
func (c *Console) StartSplash() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.splash != nil || c.screen != nil {
		return
	}
	c.suspendLocked()
	c.splashOwns = true
	c.splash = newSplash(c.screen.Width, c.screen.Height)
	c.showSplash(c.splash.img.Bounds())
}

// Progress moves the boot screen's bar to frac (0..1; never back) and
// names the step. Nothing happens once the splash has ended.
func (c *Console) Progress(frac float64, label string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.splash == nil {
		return
	}
	c.splash.progress(frac, label)
	c.showSplash(c.splash.under)
}

// EndSplash takes the boot screen down and the console's text back up
// (unless a compositor has the screen: it gives it back when it is done).
func (c *Console) EndSplash() {
	c.mu.Lock()
	owns := c.splashOwns
	c.splash = nil
	c.mu.Unlock()
	if owns {
		c.Resume()
	}
}

// DropSplash stops drawing the boot screen without putting the text back:
// a display that doesn't share this framebuffer (the Mac's DCP) is taking
// over. EndSplash later puts the text back (when the desktop ends).
func (c *Console) DropSplash() {
	c.mu.Lock()
	c.splash = nil
	c.mu.Unlock()
}

// Splashing reports whether the boot screen is up.
func (c *Console) Splashing() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.splash != nil
}

// splashWrote follows console output while the splash is up.
func (c *Console) splashWrote(p []byte) {
	c.mu.Lock()
	sp := c.splash
	if sp == nil {
		c.mu.Unlock()
		return
	}
	if sp.wrote(p) {
		c.mu.Unlock()
		c.EndSplash() // a runtime fatal error: show the text
		return
	}
	// Painting takes milliseconds and every logging driver waits for it:
	// a few times a second, not once per line.
	if now := time.Now(); now.Sub(sp.drawn) >= splashEvery {
		sp.drawn = now
		sp.paintBar()
		c.showSplash(sp.under)
	}
	c.mu.Unlock()
}

// showSplash copies r of the splash's picture to the screen. Called with
// c.mu held while the console is suspended (c.screen is the screen).
func (c *Console) showSplash(r image.Rectangle) {
	f, img := c.screen, c.splash.img
	r = r.Intersect(img.Rect).Intersect(image.Rect(0, 0, f.Width, f.Height))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			i := img.PixOffset(x, y)
			px := f.RGB(img.Pix[i], img.Pix[i+1], img.Pix[i+2])
			if f.Format == X8R8G8B8 && f.xnu.Depth == 0 {
				px |= 0xff << 24
			}
			f.set(x, y, px)
		}
	}
	f.SyncRect(r.Min.X, r.Min.Y, r.Max.X, r.Max.Y)
}
