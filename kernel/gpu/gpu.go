// Package gpu holds godeep's display capability: a Display puts Surfaces
// on screen. A driver (drivers/virtio/gpu on Parallels) publishes a Display as
// its device service; a program draws into a Surface's pixels with the CPU
// and Presents the rectangle it changed.
//
// A Surface belongs to whoever created it: when the ctx given to
// NewSurface ends (the process is killed, or returns), the driver frees
// it, and takes it off the screen if it was showing.
package gpu

import (
	"context"
	"image"
	"image/color"
	"time"
)

// Surface is a drawable image: 32-bit pixels, B, G, R, X bytes in memory
// (little-endian XRGB8888, the order simplefb and virtio-gpu share).
type Surface interface {
	Bounds() image.Rectangle
	Pix() []byte
	Stride() int // bytes per row
	// Present copies the damaged rectangle to the display (if this surface
	// is showing) and returns once the device has it.
	Present(ctx context.Context, damage image.Rectangle) error
}

// ScaledPresenter is an optional Surface capability for presenting a smaller
// BGRA8 render buffer directly to the display hardware (e.g. Apple DCP
// hardware 2× Retina scaling from 1728×1117 to 3456×2234) with zero
// intermediate panel-sized software blit and async swap pipelining.
type ScaledPresenter interface {
	PresentScaled(ctx context.Context, src []byte, w, h, stride int) error
}

// Display is the authority to put surfaces on screen.
type Display interface {
	// Size is the preferred mode: the display's size in pixels.
	Size() image.Point
	NewSurface(ctx context.Context, w, h int) (Surface, error)
	// Show puts s on screen (nil: blank the display).
	Show(ctx context.Context, s Surface) error
}

// Resizer is a Display whose preferred size can change while it runs:
// Parallels' virtio-gpu follows its window (or the Mac's screen in full
// screen) and tells the guest. Watch returns a channel that receives the
// new size after each change (only the latest if the reader is slow),
// until ctx ends. A consumer then makes surfaces of the new Size.
type Resizer interface {
	Watch(ctx context.Context) <-chan image.Point
}

// Scaler is a Display that reports its own integer UI scale factor (e.g.
// from the host OS DPI) instead of guessing scale from pixel width.
type Scaler interface {
	Scale() int
}

// Backgrounder is a Display that shows a background surface whenever no
// other surface is shown: the text console on Parallels' virtio-gpu, so
// quitting the desktop leaves the console on screen, not its last frame.
// ShowBackground(nil) removes it. The background goes on screen at once if
// the display is idle; a later Show replaces it until that surface is
// released or Show(nil).
type Backgrounder interface {
	ShowBackground(ctx context.Context, s Surface) error
}

// Cursor is a Display with a hardware pointer: the device draws it over
// whatever is showing, so moving the pointer doesn't redraw or re-upload
// the screen (virtio-gpu's cursor queue). SetCursor sets its image (at
// most 64x64, straight alpha; nil hides it) with the hot spot at hot,
// placed so the hot spot is at at; MoveCursor moves the hot spot to p.
type Cursor interface {
	SetCursor(ctx context.Context, img *image.NRGBA, hot, at image.Point) error
	MoveCursor(ctx context.Context, p image.Point) error
}

// Notch is a Display whose top rows are cut by a camera housing (the
// MacBook Pro's notch). NotchRect is the hidden rectangle in device pixels:
// its height is the rows the bar sits in, and nothing should be drawn
// across its width. An empty rectangle: no notch.
type Notch interface {
	NotchRect() image.Rectangle
}

// Mode is a size and a refresh rate a monitor can show.
type Mode struct {
	Width  int     `json:"width"`
	Height int     `json:"height"`
	Hz     float64 `json:"hz"`
}

// ModeSetter is a port whose monitor has several modes, the best first.
// SetMode picks the one closest to m for now and for monitors to come; the
// zero Mode is the monitor's best.
type ModeSetter interface {
	Modes() []Mode
	SetMode(m Mode)
}

// PickMode is the index of the mode closest to want: the same size, then
// the closest rate. Without one of that size it is the best, 0.
func PickMode(modes []Mode, want Mode) int {
	best := 0
	found := false
	off := func(m Mode) float64 { return max(m.Hz-want.Hz, want.Hz-m.Hz) }
	for i, m := range modes {
		if m.Width == want.Width && m.Height == want.Height && (!found || off(m) < off(modes[best])) {
			best, found = i, true
		}
	}
	return best
}

// Vsync is a Display that reports when each frame reached the panel: a
// timestamp per completed swap (only the latest if the reader is slow),
// until ctx ends.
type Vsync interface {
	Vsync(ctx context.Context) <-chan time.Time
}

// Pending is a device that is still bringing up a display with its own
// scanout (Vsync): dcp0 while IOMFB starts at boot. The desktop waits a
// little for it rather than settle on a plain framebuffer.
type Pending interface {
	DisplayPending() bool
}

// Offscreen is a surface in memory that no display shows: drawing done
// ahead (a picture to copy into a window, a frame to measure). Present
// does nothing.
type Offscreen struct {
	b   image.Rectangle
	pix []byte
}

// NewOffscreen makes a w by h offscreen surface, all zero.
func NewOffscreen(w, h int) *Offscreen {
	return &Offscreen{b: image.Rect(0, 0, w, h), pix: make([]byte, 4*w*h)}
}

func (o *Offscreen) Bounds() image.Rectangle                        { return o.b }
func (o *Offscreen) Pix() []byte                                    { return o.pix }
func (o *Offscreen) Stride() int                                    { return 4 * o.b.Dx() }
func (o *Offscreen) Present(context.Context, image.Rectangle) error { return nil }

// Set writes one pixel.
func Set(s Surface, x, y int, c color.RGBA) {
	if !(image.Point{x, y}.In(s.Bounds())) {
		return
	}
	p := s.Pix()[y*s.Stride()+4*x:]
	p[0], p[1], p[2], p[3] = c.B, c.G, c.R, 0xff
}

// At reads one pixel.
func At(s Surface, x, y int) color.RGBA {
	p := s.Pix()[y*s.Stride()+4*x:]
	return color.RGBA{R: p[2], G: p[1], B: p[0], A: 0xff}
}

// Fill paints a rectangle.
func Fill(s Surface, r image.Rectangle, c color.RGBA) {
	r = r.Intersect(s.Bounds())
	if r.Empty() {
		return
	}
	row := make([]byte, 4*r.Dx())
	for i := 0; i < len(row); i += 4 {
		row[i], row[i+1], row[i+2], row[i+3] = c.B, c.G, c.R, 0xff
	}
	pix, stride := s.Pix(), s.Stride()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(pix[y*stride+4*r.Min.X:], row)
	}
}

// DrawImage blends src (straight alpha) onto s with its top-left corner at
// at, touching only pixels inside clip: icons and logos over whatever is
// already drawn. Scale src to the size you want first.
func DrawImage(s Surface, at image.Point, src *image.NRGBA, clip image.Rectangle) {
	r := src.Bounds().Sub(src.Bounds().Min).Add(at).Intersect(clip).Intersect(s.Bounds())
	if r.Empty() {
		return
	}
	pix, stride := s.Pix(), s.Stride()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		sp := src.Pix[src.PixOffset(src.Bounds().Min.X+r.Min.X-at.X, src.Bounds().Min.Y+y-at.Y):]
		dp := pix[y*stride+4*r.Min.X:]
		for x := 0; x < r.Dx(); x++ {
			sr, sg, sb, sa := uint32(sp[4*x]), uint32(sp[4*x+1]), uint32(sp[4*x+2]), uint32(sp[4*x+3])
			d := dp[4*x : 4*x+4]
			switch sa {
			case 0:
			case 255:
				d[0], d[1], d[2], d[3] = byte(sb), byte(sg), byte(sr), 0xff
			default:
				inv := 255 - sa
				d[0] = byte((sb*sa + uint32(d[0])*inv + 127) / 255)
				d[1] = byte((sg*sa + uint32(d[1])*inv + 127) / 255)
				d[2] = byte((sr*sa + uint32(d[2])*inv + 127) / 255)
				d[3] = 0xff
			}
		}
	}
}

// TestPattern draws eight vertical color bars over the top three quarters
// and a horizontal gray ramp below: what `gpu test` shows, and what
// automated display checks look for in screenshots.
func TestPattern(s Surface) {
	b := s.Bounds()
	split := b.Min.Y + 3*b.Dy()/4
	for i, c := range Bars {
		x0 := b.Min.X + i*b.Dx()/len(Bars)
		x1 := b.Min.X + (i+1)*b.Dx()/len(Bars)
		Fill(s, image.Rect(x0, b.Min.Y, x1, split), c)
	}
	for x := b.Min.X; x < b.Max.X; x++ {
		v := uint8(255 * (x - b.Min.X) / max(1, b.Dx()-1))
		Fill(s, image.Rect(x, split, x+1, b.Max.Y), color.RGBA{v, v, v, 0xff})
	}
}

// Bars are the test pattern's colors, left to right.
var Bars = []color.RGBA{
	{0xff, 0xff, 0xff, 0xff}, {0xff, 0xff, 0x00, 0xff}, {0x00, 0xff, 0xff, 0xff}, {0x00, 0xff, 0x00, 0xff},
	{0xff, 0x00, 0xff, 0xff}, {0xff, 0x00, 0x00, 0xff}, {0x00, 0x00, 0xff, 0xff}, {0x00, 0x00, 0x00, 0xff},
}
