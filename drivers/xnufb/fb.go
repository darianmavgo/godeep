// Package xnufb is the boot framebuffer the way XNU uses one.
//
// The firmware (iBoot, or m1n1 standing in for it) has already pointed the
// display at a linear buffer. The kernel does not program scanout. It
// decodes the buffer's geometry and stores pixels. XNU carries the geometry
// in boot_args.Video: base, bytes per row, width, height, and one packed
// word whose bytes are depth, rotation, scale, and an extra boot rotation.
//
// This is a clean-room description of that behaviour, not a copy of XNU.
// The board maps the buffer (on the Mac it is write-back, so callers still
// flush). XNU mapped it write-combining because the bootloader's buffer
// needed no cache clean.
package xnufb

import "fmt"

// Packed-word shifts. The low byte is bits per pixel, then rotation,
// then scale (stored as scale-1), then a second rotation added to the first.
const (
	depthMask  = 0xFF
	rotShift   = 8
	scaleShift = 16
	bootShift  = 24
)

// Video is the bootloader's description of the framebuffer.
type Video struct {
	Base     uint64
	RowBytes int
	Width    int
	Height   int
	Depth    uint32 // packed; see Decode
}

// Encoding is the unpacked pixel format.
type Encoding struct {
	Depth  int // 8, 16, 30, or 32
	Rotate int // 0..3, quarter turns
	Scale  int // 1-based, as XNU reports it
}

// BPP is bytes per pixel.
func (e Encoding) BPP() int {
	if e.Depth == 8 {
		return 1
	}
	if e.Depth == 16 {
		return 2
	}
	return 4
}

// Decode unpacks a Boot_Video depth word.
func Decode(packed uint32) (Encoding, error) {
	depth := int(packed & depthMask)
	switch depth {
	case 8, 16, 30, 32:
	default:
		return Encoding{}, fmt.Errorf("xnufb: depth %d", depth)
	}
	rot := int((packed>>rotShift)&depthMask) + int((packed>>bootShift)&depthMask)
	return Encoding{
		Depth:  depth,
		Rotate: rot % 4,
		Scale:  int((packed>>scaleShift)&depthMask) + 1,
	}, nil
}

// Pack builds a depth word. scale is 1-based; rotate and bootRotate are
// quarter turns and are summed, as the bootloader does.
func Pack(depth, rotate, bootRotate, scale int) uint32 {
	if scale < 1 {
		scale = 1
	}
	return uint32(depth&depthMask) |
		uint32(rotate&depthMask)<<rotShift |
		uint32((scale-1)&depthMask)<<scaleShift |
		uint32(bootRotate&depthMask)<<bootShift
}

// DepthOf maps a device-tree "format" string onto an XNU depth.
// 16-bit here is not the device tree's r5g6b5: XNU's 16-bit pixels are
// 15-bit RGB555, so that string is left to the caller.
func DepthOf(format string) (int, bool) {
	switch format {
	case "x8r8g8b8":
		return 32, true
	case "x2r10g10b10":
		return 30, true
	default:
		return 0, false
	}
}

// RGB encodes an 8-bit colour the way XNU's boot framebuffer stores one.
//
// 32-bit is xRGB (0x00RRGGBB). 30-bit places each 8-bit channel in the top
// of a 10-bit field, low two bits clear: R<<22 | G<<12 | B<<2. 16-bit is
// RGB555. 8-bit is a direct 3-3-2 pixel; XNU's 8-bit console indexes a
// palette, which this buffer does not have.
func (e Encoding) RGB(r, g, b uint8) uint32 {
	switch e.Depth {
	case 8:
		return uint32(r>>5)<<5 | uint32(g>>5)<<2 | uint32(b>>6)
	case 16:
		return uint32(r>>3)<<10 | uint32(g>>3)<<5 | uint32(b>>3)
	case 30:
		return uint32(r)<<22 | uint32(g)<<12 | uint32(b)<<2
	default:
		return uint32(r)<<16 | uint32(g)<<8 | uint32(b)
	}
}

// Unpack reverses RGB. The low bits of a 10-bit channel are discarded.
func (e Encoding) Unpack(c uint32) (r, g, b uint8) {
	switch e.Depth {
	case 8:
		return uint8((c>>5)&7) << 5, uint8((c>>2)&7) << 5, uint8(c&3) << 6
	case 16:
		return uint8((c>>10)&0x1f) << 3, uint8((c>>5)&0x1f) << 3, uint8(c&0x1f) << 3
	case 30:
		return uint8(c >> 22), uint8(c >> 12), uint8(c >> 2)
	default:
		return uint8(c >> 16), uint8(c >> 8), uint8(c)
	}
}

// FB is linear pixel memory the display is already scanning out.
type FB struct {
	Pix           []byte
	Width, Height int
	Stride        int
	Video         Video
	Enc           Encoding
	// Flush pushes Pix[off:off+n] to a cached framebuffer. Nil when
	// stores are already visible.
	Flush func(off, n int)
}

// Open checks the bootloader's description and wraps pix.
func Open(pix []byte, v Video) (*FB, error) {
	enc, err := Decode(v.Depth)
	if err != nil {
		return nil, err
	}
	if v.Width <= 0 || v.Height <= 0 || v.RowBytes < v.Width*enc.BPP() || len(pix) < v.RowBytes*v.Height {
		return nil, fmt.Errorf("xnufb: bad geometry %dx%d stride %d (%d bytes)", v.Width, v.Height, v.RowBytes, len(pix))
	}
	return &FB{
		Pix: pix, Width: v.Width, Height: v.Height, Stride: v.RowBytes,
		Video: v, Enc: enc,
	}, nil
}

// Status is the lsdev line.
func (f *FB) Status() string {
	if f == nil {
		return "xnufb: none"
	}
	return fmt.Sprintf("%dx%d stride %d depth %d scale %d rotate %d @ %#x",
		f.Width, f.Height, f.Stride, f.Enc.Depth, f.Enc.Scale, f.Enc.Rotate, f.Video.Base)
}

// Set stores one pixel. Coordinates outside the buffer are ignored.
func (f *FB) Set(x, y int, c uint32) {
	if x < 0 || y < 0 || x >= f.Width || y >= f.Height {
		return
	}
	store(f.Pix[y*f.Stride+x*f.Enc.BPP():], c, f.Enc.BPP())
}

// At reads one pixel. Out of range is 0.
func (f *FB) At(x, y int) uint32 {
	if x < 0 || y < 0 || x >= f.Width || y >= f.Height {
		return 0
	}
	return load(f.Pix[y*f.Stride+x*f.Enc.BPP():], f.Enc.BPP())
}

// Fill paints [x0,x1) x [y0,y1), clipped to the screen.
func (f *FB) Fill(x0, y0, x1, y1 int, c uint32) {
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
	bpp := f.Enc.BPP()
	for y := y0; y < y1; y++ {
		off := y*f.Stride + x0*bpp
		span := f.Pix[off : off+(x1-x0)*bpp]
		store(span, c, bpp)
		for n := bpp; n < len(span); {
			m := n
			if m > len(span)-n {
				m = len(span) - n
			}
			copy(span[n:n+m], span[:m])
			n += m
		}
	}
}

// Sync pushes the whole buffer.
func (f *FB) Sync() {
	if f == nil || f.Flush == nil || len(f.Pix) == 0 {
		return
	}
	f.Flush(0, len(f.Pix))
}

func store(p []byte, c uint32, bpp int) {
	switch bpp {
	case 1:
		p[0] = byte(c)
	case 2:
		p[0], p[1] = byte(c), byte(c>>8)
	default:
		p[0], p[1], p[2], p[3] = byte(c), byte(c>>8), byte(c>>16), byte(c>>24)
	}
}

func load(p []byte, bpp int) uint32 {
	switch bpp {
	case 1:
		return uint32(p[0])
	case 2:
		return uint32(p[0]) | uint32(p[1])<<8
	default:
		return uint32(p[0]) | uint32(p[1])<<8 | uint32(p[2])<<16 | uint32(p[3])<<24
	}
}
