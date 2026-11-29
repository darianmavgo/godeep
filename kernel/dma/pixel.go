package dma

import (
	"errors"
	"image"
	"image/color"
)

// PageAlign is the 16 KB alignment required by Apple Silicon DART IOMMUs
// and DCP hardware planes.
const PageAlign = 16384

// PixelFormat describes the in-memory layout of a DMA pixel buffer.
type PixelFormat uint32

const (
	// FormatXRGB8888 is 32-bit little-endian BGRX (4 bytes per pixel).
	// Matches simplefb, virtio-gpu, and DCP's default 8-bit scanout format.
	FormatXRGB8888 PixelFormat = iota
	// FormatARGB8888 is 32-bit little-endian BGRA with premultiplied alpha.
	FormatARGB8888
	// FormatXRGB2101010 is 32-bit packed 10-bit-per-channel wide color (P3 / EDR).
	FormatXRGB2101010
)

// BytesPerPixel returns the byte width of one pixel in format f.
func (f PixelFormat) BytesPerPixel() int {
	switch f {
	case FormatXRGB8888, FormatARGB8888, FormatXRGB2101010:
		return 4
	default:
		return 4
	}
}

// String returns a short human-readable name for the pixel format.
func (f PixelFormat) String() string {
	switch f {
	case FormatXRGB8888:
		return "XRGB8888"
	case FormatARGB8888:
		return "ARGB8888"
	case FormatXRGB2101010:
		return "XRGB2101010"
	default:
		return "UNKNOWN"
	}
}

// PixelBuffer is a page-aligned, off-heap DMA buffer formatted as a 2D pixel
// surface suitable for direct scanout by hardware planes (e.g. Apple DCP).
//
// Because it is backed by a *dma.Buffer outside Go's heap, Go's GC will never
// move or collect it while hardware is scanning it out. Call Free() once the
// hardware has finished scanning out the buffer (e.g. after swap-complete).
type PixelBuffer struct {
	Buf    *Buffer
	Width  int
	Height int
	Stride int // bytes per row (aligned to 64 bytes for hardware scanout)
	Format PixelFormat
}

// ErrBadDimensions is returned when width or height is non-positive.
var ErrBadDimensions = errors.New("dma: pixel buffer dimensions must be positive")

// AllocPixelBuffer allocates a page-aligned (16 KB) DMA pixel buffer from a.
// Row stride is rounded up to a 64-byte boundary as required by Apple DCP.
func (a *Allocator) AllocPixelBuffer(width, height int, format PixelFormat) (*PixelBuffer, error) {
	if width <= 0 || height <= 0 {
		return nil, ErrBadDimensions
	}
	bpp := format.BytesPerPixel()
	stride := (width*bpp + 63) &^ 63
	size := stride * height
	// Round allocation up to PageAlign so DART can map whole 16 KB pages.
	allocSize := (size + PageAlign - 1) &^ (PageAlign - 1)
	buf, err := a.Alloc(allocSize, PageAlign)
	if err != nil {
		return nil, err
	}
	return &PixelBuffer{
		Buf:    buf,
		Width:  width,
		Height: height,
		Stride: stride,
		Format: format,
	}, nil
}

// Phys returns the physical base address of the pixel buffer.
func (p *PixelBuffer) Phys() uint64 { return p.Buf.Phys }

// IOVA returns the device/bus address (physical or DART-translated IOVA).
func (p *PixelBuffer) IOVA() uint64 { return p.Buf.Bus }

// Pix returns the CPU-accessible pixel slice (exact Height*Stride bytes).
func (p *PixelBuffer) Pix() []byte { return p.Buf.Bytes[:p.Height*p.Stride] }

// Bounds implements image.Image.
func (p *PixelBuffer) Bounds() image.Rectangle {
	return image.Rect(0, 0, p.Width, p.Height)
}

// ColorModel implements image.Image.
func (p *PixelBuffer) ColorModel() color.Model { return color.RGBAModel }

// At implements image.Image for XRGB8888 and ARGB8888 buffers.
func (p *PixelBuffer) At(x, y int) color.Color {
	if x < 0 || y < 0 || x >= p.Width || y >= p.Height {
		return color.RGBA{}
	}
	off := y*p.Stride + x*4
	b := p.Buf.Bytes[off : off+4]
	if p.Format == FormatXRGB2101010 {
		v := uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
		return color.RGBA{
			R: uint8((v >> 22) & 0xff),
			G: uint8((v >> 12) & 0xff),
			B: uint8((v >> 2) & 0xff),
			A: 0xff,
		}
	}
	a := b[3]
	if p.Format == FormatXRGB8888 {
		a = 0xff
	}
	return color.RGBA{R: b[2], G: b[1], B: b[0], A: a}
}

// Set implements draw.Image for XRGB8888, ARGB8888, and XRGB2101010 buffers.
func (p *PixelBuffer) Set(x, y int, c color.Color) {
	if x < 0 || y < 0 || x >= p.Width || y >= p.Height {
		return
	}
	rgba := color.RGBAModel.Convert(c).(color.RGBA)
	off := y*p.Stride + x*4
	b := p.Buf.Bytes[off : off+4]
	if p.Format == FormatXRGB2101010 {
		r10 := uint32(rgba.R) << 2
		g10 := uint32(rgba.G) << 2
		b10 := uint32(rgba.B) << 2
		v := (r10 << 20) | (g10 << 10) | b10
		b[0] = byte(v)
		b[1] = byte(v >> 8)
		b[2] = byte(v >> 16)
		b[3] = byte(v >> 24)
		return
	}
	b[0] = rgba.B
	b[1] = rgba.G
	b[2] = rgba.R
	if p.Format == FormatXRGB8888 {
		b[3] = 0xff
	} else {
		b[3] = rgba.A
	}
}

// Fill fills the entire pixel buffer with a solid color.
func (p *PixelBuffer) Fill(c color.RGBA) {
	if p.Width == 0 || p.Height == 0 {
		return
	}
	// Prepare first row, then copy it down.
	for x := 0; x < p.Width; x++ {
		p.Set(x, 0, c)
	}
	pix := p.Pix()
	row0 := pix[:p.Stride]
	for y := 1; y < p.Height; y++ {
		copy(pix[y*p.Stride:(y+1)*p.Stride], row0)
	}
}

// Free releases the underlying DMA buffer back to its allocator.
func (p *PixelBuffer) Free() {
	if p.Buf != nil {
		p.Buf.Free()
		p.Buf = nil
	}
}
