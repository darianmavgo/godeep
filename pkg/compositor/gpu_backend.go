package compositor

import (
	"context"
	"image"
	"time"

	"godeep/kernel/dma"
	"godeep/kernel/gpu"
)

// GPUDisplayBackend adapts godeep's single-plane gpu.Display (simplefb,
// virtio-gpu / simplefb on Parallels) to the compositor.DisplayBackend
// interface with MaxPlanes=1.
type GPUDisplayBackend struct {
	disp  gpu.Display
	surf  gpu.Surface
	size  image.Point
	vsync chan time.Time

	filter Filter
}

// SetFilter changes the picture from the next Submit on; the caller submits
// the whole screen then. Same goroutine as Submit.
func (b *GPUDisplayBackend) SetFilter(f Filter) { b.filter = f }

// NewGPUDisplayBackend creates a single-plane DisplayBackend over disp.
// Call Close or cancel ctx to release the underlying gpu.Surface.
func NewGPUDisplayBackend(ctx context.Context, disp gpu.Display) (*GPUDisplayBackend, error) {
	size := disp.Size()
	surf, err := disp.NewSurface(ctx, size.X, size.Y)
	if err != nil {
		return nil, err
	}
	if err := disp.Show(ctx, surf); err != nil {
		return nil, err
	}
	return &GPUDisplayBackend{
		disp:  disp,
		surf:  surf,
		size:  size,
		vsync: make(chan time.Time, 1),
	}, nil
}

// Caps reports a single-plane XRGB8888 display.
func (b *GPUDisplayBackend) Caps() BackendCaps {
	return BackendCaps{
		Size:         b.size,
		MaxPlanes:    1,
		NativeFormat: dma.FormatXRGB8888,
	}
}

// Vsync returns the swap-complete / vsync tick channel.
func (b *GPUDisplayBackend) Vsync() <-chan time.Time { return b.vsync }

// Submit copies the flattened base plane into the gpu.Surface and presents it.
func (b *GPUDisplayBackend) Submit(ctx context.Context, frame Frame) error {
	if len(frame.Planes) == 0 {
		return nil
	}
	p := frame.Planes[0]
	var src []byte
	if p.Buffer != nil {
		src = p.Buffer.Pix()
	} else {
		src = p.Pixels
	}
	if len(src) == 0 {
		return nil
	}
	dst := b.surf.Pix()
	dstStride := b.surf.Stride()
	rowBytes := min(p.Stride, dstStride)
	rows := min(b.size.Y, len(src)/p.Stride)
	// only the damaged parts changed (Frame.Damage)
	f := b.filter
	filtered := !f.plain() && src != nil && rowBytes >= 4*b.size.X && rows >= b.size.Y
	var out gpu.Areas
	for _, d := range frame.Damage {
		if d = d.Intersect(image.Rect(0, 0, rowBytes/4, rows)); filtered && !d.Empty() {
			d = f.Out(d, b.size)
		}
		out.Add(d)
	}
	if out.Empty() {
		return nil
	}
	for _, d := range out.All() {
		if filtered {
			f.apply(dst, dstStride, src, p.Stride, d, b.size)
		} else {
			BlitRect(dst, dstStride, src, p.Stride, d)
		}
	}
	err := gpu.PresentAreas(ctx, b.surf, out.All())
	if err == nil {
		select {
		case b.vsync <- time.Now():
		default:
		}
	}
	return err
}
