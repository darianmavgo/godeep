package agx

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"sync"

	"godeep/kernel/gpu"
)

// Display implements kernel/gpu.Display backed by an AGX GPU user VM and an
// optional hardware scanout callback (e.g. DCP or simplefb).
type Display struct {
	mu      sync.Mutex
	g       *GPU
	vm      *VM
	size    image.Point
	scanout func(pix []byte, stride int, damage image.Rectangle) error
	shown   *Surface
	bg      *Surface
}

var (
	_ gpu.Display      = (*Display)(nil)
	_ gpu.Backgrounder = (*Display)(nil)
)

// NewDisplay creates a Stage 5 gpu.Display attached to g (creating a dedicated
// GPU VM when g's VMManager is initialized; falls back to heap-backed surfaces
// if g is nil or uninitialized).
func NewDisplay(ctx context.Context, g *GPU, size image.Point, scanout func(pix []byte, stride int, damage image.Rectangle) error) (*Display, error) {
	if size.X <= 0 || size.Y <= 0 {
		return nil, errors.New("agx: invalid display size")
	}
	d := &Display{g: g, size: size, scanout: scanout}
	if g != nil {
		if vm, err := g.NewVM(ctx); err == nil {
			d.vm = vm
		}
	}
	return d, nil
}

// Size implements gpu.Display.
func (d *Display) Size() image.Point { return d.size }

// Close releases the display's GPU VM (if any).
func (d *Display) Close(ctx context.Context) error {
	d.mu.Lock()
	vm := d.vm
	d.vm = nil
	d.mu.Unlock()
	if vm != nil {
		return vm.Close(ctx)
	}
	return nil
}

// Surface is a GPU-mapped XRGB8888 drawable surface implementing gpu.Surface.
type Surface struct {
	d      *Display
	bounds image.Rectangle
	stride int
	pix    []byte
	obj    *Object // non-nil when mapped into d.vm
}

var _ gpu.Surface = (*Surface)(nil)

func (s *Surface) Bounds() image.Rectangle { return s.bounds }
func (s *Surface) Pix() []byte             { return s.pix }
func (s *Surface) Stride() int             { return s.stride }

// ClearGPU submits a Fill32 compute shader over the entire surface (falling
// back to gpu.Fill if the GPU firmware is not active).
func (s *Surface) ClearGPU(ctx context.Context, c color.RGBA) error {
	if s.obj != nil && s.d.g != nil && s.d.vm != nil {
		var uni [16]byte
		binary.LittleEndian.PutUint64(uni[0:], s.obj.VA)
		binary.LittleEndian.PutUint32(uni[8:], uint32(s.bounds.Dx()*s.bounds.Dy()))
		uni[12], uni[13], uni[14], uni[15] = c.B, c.G, c.R, 0xff
		_, err := s.d.g.SubmitCompute(ctx, ComputeJob{
			VM:       s.d.vm,
			Shader:   ShaderFill32,
			Grid:     [3]uint32{uint32((s.bounds.Dx()*s.bounds.Dy() + 63) / 64), 1, 1},
			Uniforms: uni[:],
		})
		if err == nil {
			return nil
		}
	}
	gpu.Fill(s, s.bounds, c)
	return nil
}

// Present implements gpu.Surface.
func (s *Surface) Present(ctx context.Context, damage image.Rectangle) error {
	d := s.d
	d.mu.Lock()
	active := d.shown == s || (d.shown == nil && d.bg == s)
	scanout := d.scanout
	d.mu.Unlock()
	if !active || scanout == nil {
		return nil
	}
	r := damage.Intersect(s.bounds)
	if r.Empty() {
		return nil
	}
	return scanout(s.pix, s.stride, r)
}

// NewSurface implements gpu.Display.
func (d *Display) NewSurface(ctx context.Context, w, h int) (gpu.Surface, error) {
	if w <= 0 || h <= 0 {
		return nil, errors.New("agx: invalid surface dimensions")
	}
	stride := w * 4
	size := stride * h
	s := &Surface{
		d:      d,
		bounds: image.Rect(0, 0, w, h),
		stride: stride,
	}
	d.mu.Lock()
	vm := d.vm
	d.mu.Unlock()
	if vm != nil {
		if obj, err := vm.Alloc(size, ProtGPUSharedRW); err == nil {
			s.obj = obj
			s.pix = obj.Bytes()[:size]
		}
	}
	if s.pix == nil {
		s.pix = make([]byte, size)
	}
	context.AfterFunc(ctx, func() {
		d.mu.Lock()
		if d.shown == s {
			d.shown = nil
		}
		if d.bg == s {
			d.bg = nil
		}
		d.mu.Unlock()
	})
	return s, nil
}

// Show implements gpu.Display.
func (d *Display) Show(ctx context.Context, surf gpu.Surface) error {
	var s *Surface
	if surf != nil {
		var ok bool
		s, ok = surf.(*Surface)
		if !ok {
			return errors.New("agx: foreign surface")
		}
	}
	d.mu.Lock()
	d.shown = s
	target := d.shown
	if target == nil {
		target = d.bg
	}
	scanout := d.scanout
	d.mu.Unlock()
	if target != nil && scanout != nil {
		return scanout(target.pix, target.stride, target.bounds)
	}
	return nil
}

// ShowBackground implements gpu.Backgrounder.
func (d *Display) ShowBackground(ctx context.Context, surf gpu.Surface) error {
	var s *Surface
	if surf != nil {
		var ok bool
		s, ok = surf.(*Surface)
		if !ok {
			return errors.New("agx: foreign surface")
		}
	}
	d.mu.Lock()
	d.bg = s
	idle := d.shown == nil
	scanout := d.scanout
	d.mu.Unlock()
	if idle && s != nil && scanout != nil {
		return scanout(s.pix, s.stride, s.bounds)
	}
	return nil
}
