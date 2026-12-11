// Package simplefb is a text console on a firmware-provided framebuffer: the
// "simple-framebuffer" that m1n1 (and U-Boot, and Parallels's ramfb) leave set up
// and describe in the device tree. No display driver is needed: drawing is
// just writing pixels to memory.
package simplefb

import (
	"fmt"
	"image"
	"image/color"

	"godeep/drivers/xnufb"
)

// Format is a device-tree "format" string.
type Format string

const (
	X8R8G8B8    Format = "x8r8g8b8"    // 32 bpp
	X2R10G10B10 Format = "x2r10g10b10" // 32 bpp, 10 bits per channel (Apple XDR displays)
	R5G6B5      Format = "r5g6b5"      // 16 bpp
)

// Framebuffer is linear pixel memory.
type Framebuffer struct {
	Pix           []byte // Stride*Height bytes
	Width, Height int
	Stride        int // bytes per row
	Format        Format
	// Flush pushes Pix[off:off+n] out to a display that reads memory the
	// CPU is caching. Nil when stores are already visible (uncached, or a
	// test buffer). The Mac's framebuffer is write-back; without this the
	// screen keeps the previous frame.
	Flush func(off, n int)
	// dirty0:dirty1 is the byte range written since the last clean.
	// dirty1 <= dirty0 means nothing is pending. Sync cleans that range
	// only: cleaning the whole frame on every line repeats the cost the
	// uncached fills had.
	dirty0, dirty1 int
	// xnu, when set, is the boot framebuffer's pixel encoding. Drawing
	// stays here; the stored words follow drivers/xnufb.
	xnu xnufb.Encoding
}

// UseXNU stores pixels with e. A zero Encoding leaves Format in charge.
func (f *Framebuffer) UseXNU(e xnufb.Encoding) {
	if e.Depth == 0 {
		return
	}
	f.xnu = e
}

func (f *Framebuffer) bpp() int {
	if f.xnu.Depth != 0 {
		return f.xnu.BPP()
	}
	if f.Format == R5G6B5 {
		return 2
	}
	return 4
}

// Validate checks the description before anything is drawn.
func (f *Framebuffer) Validate() error {
	switch f.Format {
	case X8R8G8B8, X2R10G10B10, R5G6B5:
	default:
		return fmt.Errorf("simplefb: unsupported format %q", f.Format)
	}
	if f.Width <= 0 || f.Height <= 0 || f.Stride < f.Width*f.bpp() || len(f.Pix) < f.Stride*f.Height {
		return fmt.Errorf("simplefb: bad geometry %dx%d stride %d (%d bytes)", f.Width, f.Height, f.Stride, len(f.Pix))
	}
	return nil
}

// RGB encodes an 8-bit-per-channel colour in the framebuffer's format.
func (f *Framebuffer) RGB(r, g, b uint8) uint32 {
	if f.xnu.Depth != 0 {
		return f.xnu.RGB(r, g, b)
	}
	switch f.Format {
	case X2R10G10B10:
		e := func(c uint8) uint32 { return uint32(c)<<2 | uint32(c)>>6 }
		return e(r)<<20 | e(g)<<10 | e(b)
	case R5G6B5:
		return uint32(r>>3)<<11 | uint32(g>>2)<<5 | uint32(b>>3)
	}
	return uint32(r)<<16 | uint32(g)<<8 | uint32(b)
}

func (f *Framebuffer) rgbaAt(x, y int) color.RGBA {
	if f.xnu.Depth != 0 {
		r, g, b := f.xnu.Unpack(f.get(x, y))
		return color.RGBA{r, g, b, 255}
	}
	o := y*f.Stride + x*f.bpp()
	switch f.Format {
	case R5G6B5:
		v := uint16(f.Pix[o]) | uint16(f.Pix[o+1])<<8
		return color.RGBA{uint8(v>>11) << 3, uint8(v>>5&0x3f) << 2, uint8(v&0x1f) << 3, 255}
	case X2R10G10B10:
		v := uint32(f.Pix[o]) | uint32(f.Pix[o+1])<<8 | uint32(f.Pix[o+2])<<16 | uint32(f.Pix[o+3])<<24
		return color.RGBA{uint8(v >> 22), uint8(v >> 12), uint8(v >> 2), 255}
	}
	return color.RGBA{f.Pix[o+2], f.Pix[o+1], f.Pix[o], 255}
}

// Image decodes the framebuffer into an RGBA image (e.g. to save a
// screenshot of a memory dump as PNG). The framebuffer must be Valid.
func (f *Framebuffer) Image() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
	for y := 0; y < f.Height; y++ {
		for x := 0; x < f.Width; x++ {
			img.SetRGBA(x, y, f.rgbaAt(x, y))
		}
	}
	return img
}

func (f *Framebuffer) set(x, y int, c uint32) {
	o := y*f.Stride + x*f.bpp()
	bpp := f.bpp()
	if bpp == 2 {
		f.Pix[o], f.Pix[o+1] = byte(c), byte(c>>8)
	} else {
		f.Pix[o], f.Pix[o+1], f.Pix[o+2], f.Pix[o+3] = byte(c), byte(c>>8), byte(c>>16), byte(c>>24)
	}
	f.touch(o, bpp)
}

// fillRect fills [x0,x1) x [y0,y1) with c, clipped to the screen.
// One pixel is stored, then the row is grown by copy, which is a wide
// move. A byte loop does not merge on the uncached framebuffer, and a
// full frame of those (3456x2160) is most of the time boot spends before
// the first prompt.
func (f *Framebuffer) fillRect(x0, y0, x1, y1 int, c uint32) {
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > f.Width {
		x1 = f.Width
	}
	if y1 > f.Height {
		y1 = f.Height
	}
	if x0 >= x1 || y0 >= y1 {
		return
	}
	bpp := f.bpp()
	for y := y0; y < y1; y++ {
		off := y*f.Stride + x0*bpp
		fillPat(f.Pix[off:off+(x1-x0)*bpp], c, bpp)
	}
	// One contiguous range: the rows in between are stride-aligned, so the
	// span from the first pixel to the last includes them.
	f.touch(y0*f.Stride+x0*bpp, (y1-y0-1)*f.Stride+(x1-x0)*bpp)
}

func (f *Framebuffer) fill(y0, y1 int, c uint32) {
	f.fillRect(0, y0, f.Width, y1, c)
}

// fillPat repeats the low bpp bytes of c through p. len(p) is a multiple of bpp.
func fillPat(p []byte, c uint32, bpp int) {
	if len(p) < bpp {
		return
	}
	if bpp == 2 {
		p[0], p[1] = byte(c), byte(c>>8)
	} else {
		p[0], p[1], p[2], p[3] = byte(c), byte(c>>8), byte(c>>16), byte(c>>24)
	}
	for n := bpp; n < len(p); {
		m := n
		if m > len(p)-n {
			m = len(p) - n
		}
		copy(p[n:n+m], p[:m])
		n += m
	}
}

// touch marks Pix[off:off+n] as needing a clean. The pending range is the
// bounding span of every mark since the last clean.
func (f *Framebuffer) touch(off, n int) {
	if f == nil || n <= 0 || len(f.Pix) == 0 {
		return
	}
	if off < 0 {
		n += off
		off = 0
	}
	if off >= len(f.Pix) || n <= 0 {
		return
	}
	end := off + n
	if end > len(f.Pix) {
		end = len(f.Pix)
	}
	if f.dirty1 <= f.dirty0 {
		f.dirty0, f.dirty1 = off, end
		return
	}
	if off < f.dirty0 {
		f.dirty0 = off
	}
	if end > f.dirty1 {
		f.dirty1 = end
	}
}

// cover drops the pending range when [off, off+n) already includes it.
func (f *Framebuffer) cover(off, n int) {
	if f == nil || n <= 0 || f.dirty1 <= f.dirty0 {
		return
	}
	end := off + n
	if f.dirty0 >= off && f.dirty1 <= end {
		f.dirty0, f.dirty1 = 0, 0
	}
}

// Sync pushes the bytes written since the last clean. No-op when nothing
// was written, or when Flush is nil (the pending range is still dropped).
func (f *Framebuffer) Sync() {
	if f == nil || f.dirty1 <= f.dirty0 {
		return
	}
	off, n := f.dirty0, f.dirty1-f.dirty0
	f.dirty0, f.dirty1 = 0, 0
	if f.Flush != nil && n > 0 {
		f.Flush(off, n)
	}
}

// SyncRect pushes the full rows covering [x0,x1) x [y0,y1).
func (f *Framebuffer) SyncRect(x0, y0, x1, y1 int) {
	if f == nil || f.Flush == nil || x0 >= x1 {
		return
	}
	if y0 < 0 {
		y0 = 0
	}
	if y1 > f.Height {
		y1 = f.Height
	}
	if y0 >= y1 {
		return
	}
	// Whole rows: Flush takes one contiguous range, and a row is contiguous.
	off := y0 * f.Stride
	n := (y1 - y0) * f.Stride
	if off < 0 || n <= 0 || off >= len(f.Pix) {
		return
	}
	if off+n > len(f.Pix) {
		n = len(f.Pix) - off
	}
	f.cover(off, n)
	if f.Flush != nil {
		f.Flush(off, n)
	}
}

func (f *Framebuffer) get(x, y int) uint32 {
	o := y*f.Stride + x*f.bpp()
	if f.bpp() == 2 {
		return uint32(f.Pix[o]) | uint32(f.Pix[o+1])<<8
	}
	return uint32(f.Pix[o]) | uint32(f.Pix[o+1])<<8 | uint32(f.Pix[o+2])<<16 | uint32(f.Pix[o+3])<<24
}

// BlitRGBX draws a w x h block of 4-byte RGBX pixels (r, g, b, unused) at
// x, y, clipped to the screen, then syncs it (m1n1 fb_blit, PIX_FMT_XRGB:
// GoBoot's logo).
func (f *Framebuffer) BlitRGBX(x, y, w, h int, pix []byte) {
	if len(pix) < 4*w*h {
		return
	}
	for j := 0; j < h; j++ {
		if y+j < 0 || y+j >= f.Height {
			continue
		}
		for i := 0; i < w; i++ {
			if x+i < 0 || x+i >= f.Width {
				continue
			}
			p := pix[4*(j*w+i):]
			f.set(x+i, y+j, f.RGB(p[0], p[1], p[2]))
		}
	}
	f.SyncRect(x, y, x+w, y+h)
}
