package compositor

import (
	"image"
	"image/color"
	"image/draw"
	"sync/atomic"

	"godeep/kernel/gpu"
)

// HWBlitter is an optional hardware 2D blitter and filter accelerator (for
// example backed by drivers/apple/agx compute shaders). Each method returns
// true when the hardware completed the operation; returning false causes the
// compositor to transparently fall back to the CPU implementation.
type HWBlitter interface {
	// BlitRect copies rect from src to dst (both linear XRGB8888/BGRX bytes).
	BlitRect(dst []byte, dstride int, src []byte, sstride int, rect image.Rectangle) bool

	// BlendRect alpha-blends src (linear RGBA bytes) onto dst (linear RGBA
	// bytes) over dstRect sampling from srcOffset with layer opacity in [0,1].
	BlendRect(dst []byte, dstride int, src []byte, sstride int, dstRect image.Rectangle, srcOffset image.Point, opacity float64) bool

	// ApplyFilter applies f (warmth, zoom, dim) from src (BGRX) onto dst (BGRX)
	// over out for a display of size.
	ApplyFilter(f Filter, dst []byte, dstride int, src []byte, sstride int, out image.Rectangle, size image.Point) bool
}

type blitterBox struct {
	b HWBlitter
}

var hwBlitter atomic.Pointer[blitterBox]

// RegisterHWBlitter installs b as the compositor's optional hardware 2D
// blitter/filter backend. Passing nil clears the registration and restores
// CPU-only compositing.
func RegisterHWBlitter(b HWBlitter) {
	if b == nil {
		hwBlitter.Store(nil)
		return
	}
	hwBlitter.Store(&blitterBox{b: b})
}

// CurrentHWBlitter returns the currently registered HWBlitter, or nil when
// software compositing is active.
func CurrentHWBlitter() HWBlitter {
	box := hwBlitter.Load()
	if box == nil {
		return nil
	}
	return box.b
}

// BlitRect copies rect from src to dst (linear 4-byte BGRX/XRGB pixels), using
// the registered HWBlitter if present and supported, otherwise falling back to
// CPU row copies.
func BlitRect(dst []byte, dstride int, src []byte, sstride int, rect image.Rectangle) {
	if rect.Empty() || dstride <= 0 || sstride <= 0 {
		return
	}
	if b := CurrentHWBlitter(); b != nil && b.BlitRect(dst, dstride, src, sstride, rect) {
		return
	}
	gpu.CopyRows(
		dst[rect.Min.Y*dstride+4*rect.Min.X:], dstride,
		src[rect.Min.Y*sstride+4*rect.Min.X:], sstride,
		4*rect.Dx(), rect.Dy(),
	)
}

// BlendRect alpha-blends src onto dst over dstRect at srcOffset with opacity
// in [0,1], using the registered HWBlitter when available and falling back to
// CPU Porter-Duff Over blending otherwise.
func BlendRect(dst *image.RGBA, dstRect image.Rectangle, src *image.RGBA, srcOffset image.Point, opacity float64) {
	if dst == nil || src == nil || opacity <= 0 {
		return
	}
	dstRect = dstRect.Intersect(dst.Bounds())
	if dstRect.Empty() {
		return
	}
	if opacity > 1 {
		opacity = 1
	}
	if b := CurrentHWBlitter(); b != nil && b.BlendRect(dst.Pix, dst.Stride, src.Pix, src.Stride, dstRect, srcOffset, opacity) {
		return
	}
	if opacity >= 1.0 {
		draw.Draw(dst, dstRect, src, srcOffset, draw.Over)
		return
	}
	mask := &image.Uniform{C: color.Alpha{A: uint8(opacity*255 + 0.5)}}
	draw.DrawMask(dst, dstRect, src, srcOffset, mask, image.Point{}, draw.Over)
}
