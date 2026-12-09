// Package compositor implements Layer 2 of godeep's Core Animation UI stack:
// a plane planner and hybrid hardware/software compositor.
//
// Given an immutable *ca.RenderNode tree and a DisplayBackend's hardware plane
// budget (BackendCaps):
//   - Hardware promotion: eligible top-level/high-frequency layers with DMA
//     backing buffers are promoted directly to hardware planes (zero-copy).
//   - Software fallback: layers that exceed the plane budget, lack DMA backing,
//     or require clipping are flattened into a single backing buffer using
//     pure-Go blending and submitted as the base plane.
//   - Portability: on Parallels (gpu.Display, MaxPlanes=1), all layers
//     flatten into one linear buffer; on Apple Silicon DCP (MaxPlanes>=2),
//     promoted layers bypass CPU composition entirely.
package compositor

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"time"

	"godeep/kernel/dma"
	"godeep/pkg/ca"
)

// BackendCaps describes the hardware plane capabilities of a DisplayBackend.
type BackendCaps struct {
	Size                   image.Point
	MaxPlanes              int // 1 for flat framebuffers; 2+ for DCP hardware planes
	SupportsHardwareCursor bool
	SupportsScaling        bool
	SupportsAlpha          bool
	NativeFormat           dma.PixelFormat
}

// Plane is a single hardware scanout plane descriptor submitted atomically.
type Plane struct {
	LayerID ca.LayerID
	Buffer  *dma.PixelBuffer // non-nil when backed by DMA memory
	Pixels  []byte           // fallback linear XRGB8888/ARGB8888 bytes when Buffer == nil
	Stride  int
	SrcRect image.Rectangle
	DstRect image.Rectangle
	Opacity float64
	ZOrder  int
}

// Frame is an atomic set of hardware planes for one vsync interval.
type Frame struct {
	Planes []Plane
	Damage image.Rectangle
}

// DisplayBackend is the minimal hardware abstraction implemented by both
// Apple Silicon DCP (multi-plane) and Parallels gpu.Display (single-plane).
type DisplayBackend interface {
	Caps() BackendCaps
	Submit(ctx context.Context, frame Frame) error
	Vsync() <-chan time.Time
}

// PlanStats summarizes how a frame was split between hardware and software.
type PlanStats struct {
	PromotedPlanes int
	SoftwareLayers int
	TotalPlanes    int
}

// Compositor plans hardware planes from a ca.RenderNode tree, flattens
// non-promoted layers into a software backing buffer, and submits atomic frames.
type Compositor struct {
	backend DisplayBackend
	dmaPool *dma.Allocator // optional; if non-nil, software fallback uses a DMA PixelBuffer
	swDMA   *dma.PixelBuffer
	swImg   *image.RGBA
	swPix   []byte
}

// New creates a Compositor targeting backend. If dmaPool is non-nil, the
// software fallback plane is allocated as a 16 KB-aligned DMA PixelBuffer so
// DCP can scan it out directly alongside promoted hardware planes.
func New(backend DisplayBackend, dmaPool *dma.Allocator) *Compositor {
	return &Compositor{
		backend: backend,
		dmaPool: dmaPool,
	}
}

// Close frees any DMA software fallback buffer owned by the Compositor.
func (c *Compositor) Close() {
	if c.swDMA != nil {
		c.swDMA.Free()
		c.swDMA = nil
	}
}

// Compose plans and submits one atomic Frame for root.
func (c *Compositor) Compose(ctx context.Context, root *ca.RenderNode) (PlanStats, error) {
	caps := c.backend.Caps()
	return c.ComposeDamage(ctx, root, image.Rect(0, 0, caps.Size.X, caps.Size.Y))
}

// ComposeDamage is Compose when only damage changed since the last frame:
// the backend copies and presents just that (a full Retina frame is 30 MB,
// ~100 ms through Parallels' virtio-gpu; a typed character is a few KB).
func (c *Compositor) ComposeDamage(ctx context.Context, root *ca.RenderNode, damage image.Rectangle) (PlanStats, error) {
	caps := c.backend.Caps()
	damage = damage.Intersect(image.Rect(0, 0, caps.Size.X, caps.Size.Y))
	if root == nil {
		return PlanStats{}, c.backend.Submit(ctx, Frame{})
	}

	// Flatten render tree into painter's order (back-to-front).
	var flat []*ca.RenderNode
	collectNodes(root, &flat)

	// Decide which layers can be promoted to dedicated hardware planes.
	// Reserve 1 plane for the software fallback composite if any layer cannot
	// be promoted.
	maxPromoted := caps.MaxPlanes - 1
	if maxPromoted < 0 {
		maxPromoted = 0
	}

	var promoted []*ca.RenderNode
	var software []*ca.RenderNode

	// Scan from front-to-back (topmost layers first) for promotion candidates:
	// cursor, overlays, active workspace.
	promotedSet := make(map[*ca.RenderNode]bool)
	for i := len(flat) - 1; i >= 0 && len(promoted) < maxPromoted; i-- {
		n := flat[i]
		if canPromote(n, caps) {
			promotedSet[n] = true
			promoted = append(promoted, n)
		}
	}
	// Preserve back-to-front Z-order for promoted planes.
	for i, j := 0, len(promoted)-1; i < j; i, j = i+1, j-1 {
		promoted[i], promoted[j] = promoted[j], promoted[i]
	}

	for _, n := range flat {
		if !promotedSet[n] {
			software = append(software, n)
		}
	}

	// If every single layer was promotable and we still had room, we can promote
	// the last one too without needing a software plane.
	var planes []Plane
	z := 0

	if len(software) > 0 {
		swPlane, err := c.renderSoftware(software, caps)
		if err != nil {
			return PlanStats{}, err
		}
		swPlane.ZOrder = z
		z++
		planes = append(planes, swPlane)
	}

	for _, n := range promoted {
		planes = append(planes, Plane{
			LayerID: n.ID,
			Buffer:  n.Backing,
			Stride:  n.Backing.Stride,
			SrcRect: n.SrcBounds,
			DstRect: n.Frame,
			Opacity: n.Opacity,
			ZOrder:  z,
		})
		z++
	}

	frame := Frame{
		Planes: planes,
		Damage: damage,
	}
	stats := PlanStats{
		PromotedPlanes: len(promoted),
		SoftwareLayers: len(software),
		TotalPlanes:    len(planes),
	}
	return stats, c.backend.Submit(ctx, frame)
}

func collectNodes(n *ca.RenderNode, out *[]*ca.RenderNode) {
	if n == nil || n.Opacity <= 0 {
		return
	}
	*out = append(*out, n)
	for _, ch := range n.Children {
		collectNodes(ch, out)
	}
}

func canPromote(n *ca.RenderNode, caps BackendCaps) bool {
	if caps.MaxPlanes <= 1 || !n.Promotable || n.Backing == nil {
		return false
	}
	if n.Opacity < 1.0 && !caps.SupportsAlpha {
		return false
	}
	scaled := n.Frame.Dx() != n.SrcBounds.Dx() || n.Frame.Dy() != n.SrcBounds.Dy()
	if scaled && !caps.SupportsScaling {
		return false
	}
	return true
}

func (c *Compositor) renderSoftware(nodes []*ca.RenderNode, caps BackendCaps) (Plane, error) {
	w, h := caps.Size.X, caps.Size.Y
	if w <= 0 || h <= 0 {
		w, h = 1, 1
	}

	// Fast path: a single opaque full-screen linear BGRX layer (e.g. wm scene)
	// can be submitted directly without an extra RGBA conversion pass.
	if c.dmaPool == nil && len(nodes) > 0 && len(nodes[0].Pixels) > 0 && nodes[0].Stride > 0 {
		onlyScene := true
		for _, n := range nodes[1:] {
			if n.Backing != nil || len(n.Pixels) > 0 || n.Color.A > 0 {
				onlyScene = false
				break
			}
		}
		if onlyScene {
			n := nodes[0]
			return Plane{
				LayerID: n.ID,
				Pixels:  n.Pixels,
				Stride:  n.Stride,
				SrcRect: image.Rect(0, 0, w, h),
				DstRect: image.Rect(0, 0, w, h),
				Opacity: n.Opacity,
				ZOrder:  0,
			}, nil
		}
	}

	if c.swImg == nil || c.swImg.Bounds().Dx() != w || c.swImg.Bounds().Dy() != h {
		c.swImg = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	// Clear backing buffer.
	draw.Draw(c.swImg, c.swImg.Bounds(), image.Transparent, image.Point{}, draw.Src)

	for _, n := range nodes {
		dst := n.Frame.Intersect(c.swImg.Bounds())
		if dst.Empty() {
			continue
		}
		if n.Backing != nil {
			draw.Draw(c.swImg, dst, n.Backing, n.SrcBounds.Min.Add(dst.Min.Sub(n.Frame.Min)), draw.Over)
		} else if n.Color.A > 0 {
			col := n.Color
			if n.Opacity < 1.0 {
				col.A = uint8(float64(col.A) * n.Opacity)
			}
			draw.Draw(c.swImg, dst, &image.Uniform{C: col}, image.Point{}, draw.Over)
		}
	}

	// If a DMA pool is provided, copy into a 16 KB-aligned DMA PixelBuffer so
	// DCP can scan it out directly.
	if c.dmaPool != nil {
		if c.swDMA == nil || c.swDMA.Width != w || c.swDMA.Height != h {
			if c.swDMA != nil {
				c.swDMA.Free()
			}
			pb, err := c.dmaPool.AllocPixelBuffer(w, h, caps.NativeFormat)
			if err != nil {
				return Plane{}, err
			}
			c.swDMA = pb
		}
		copyRGBAToPixelBuffer(c.swDMA, c.swImg)
		return Plane{
			Buffer:  c.swDMA,
			Stride:  c.swDMA.Stride,
			SrcRect: image.Rect(0, 0, w, h),
			DstRect: image.Rect(0, 0, w, h),
			Opacity: 1.0,
		}, nil
	}

	// Linear XRGB8888 fallback for gpu.Display / hosted tests.
	stride := w * 4
	if cap(c.swPix) < h*stride {
		c.swPix = make([]byte, h*stride)
	}
	pix := c.swPix[:h*stride]
	for y := 0; y < h; y++ {
		srcRow := c.swImg.Pix[y*c.swImg.Stride:]
		dstRow := pix[y*stride:]
		for x := 0; x < w; x++ {
			si, di := x*4, x*4
			dstRow[di+0] = srcRow[si+2] // B
			dstRow[di+1] = srcRow[si+1] // G
			dstRow[di+2] = srcRow[si+0] // R
			dstRow[di+3] = 0xff         // X
		}
	}
	return Plane{
		Pixels:  pix,
		Stride:  stride,
		SrcRect: image.Rect(0, 0, w, h),
		DstRect: image.Rect(0, 0, w, h),
		Opacity: 1.0,
	}, nil
}

func copyRGBAToPixelBuffer(dst *dma.PixelBuffer, src *image.RGBA) {
	b := src.Bounds()
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			off := y*src.Stride + x*4
			dst.Set(x, y, color.RGBA{
				R: src.Pix[off+0],
				G: src.Pix[off+1],
				B: src.Pix[off+2],
				A: src.Pix[off+3],
			})
		}
	}
}
