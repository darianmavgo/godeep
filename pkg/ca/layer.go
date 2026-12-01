// Package ca implements a Core Animation–inspired retained layer tree for
// godeep. Instead of redrawing a flat framebuffer every frame, UI elements own
// independent rectangular backing stores (*dma.PixelBuffer) and metadata.
//
// Three-tree architecture:
//   - Model Tree: target property values mutated by app/kernel code inside a
//     Transaction (Commit).
//   - Presentation Tree: interpolated in-flight values evaluated at a given
//     vsync timestamp from active Animations.
//   - Render Tree: an immutable snapshot (*RenderNode) produced atomically for
//     the compositor (pkg/compositor) to plan hardware planes without holding
//     any locks.
package ca

import (
	"context"
	"image"
	"image/color"
	"math"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"godeep/kernel/dma"
)

// LayerID uniquely identifies a Layer within a Tree.
type LayerID uint64

var nextLayerID atomic.Uint64

// Easing maps normalized time t in [0, 1] to an interpolation factor.
type Easing func(t float64) float64

// Linear is constant-speed interpolation.
func Linear(t float64) float64 { return t }

// EaseInOut is a smooth cubic S-curve.
func EaseInOut(t float64) float64 {
	if t < 0.5 {
		return 4 * t * t * t
	}
	f := -2*t + 2
	return 1 - (f*f*f)/2
}

// Property identifies an animatable scalar property on a Layer.
type Property uint8

const (
	PropPosX Property = iota
	PropPosY
	PropScaleX
	PropScaleY
	PropOpacity
)

// Animation interpolates one scalar property from From to To over Duration.
type Animation struct {
	Prop     Property
	From     float64
	To       float64
	Start    time.Time
	Duration time.Duration
	Ease     Easing
}

// Evaluate returns the interpolated value at now and whether the animation has
// finished.
func (a Animation) Evaluate(now time.Time) (val float64, done bool) {
	if a.Duration <= 0 || !now.After(a.Start) {
		if a.Duration <= 0 {
			return a.To, true
		}
		return a.From, false
	}
	elapsed := now.Sub(a.Start)
	if elapsed >= a.Duration {
		return a.To, true
	}
	t := float64(elapsed) / float64(a.Duration)
	ease := a.Ease
	if ease == nil {
		ease = Linear
	}
	return a.From + (a.To-a.From)*ease(t), false
}

// Layer is a node in the Model Tree. Mutate fields only while holding the
// owning Tree's Transaction (via Tree.Commit).
type Layer struct {
	ID           LayerID
	Name         string
	Bounds       image.Rectangle // local pixel bounds (typically (0,0)-(W,H))
	PosX, PosY   float64         // top-left position in parent coordinates
	ScaleX       float64         // horizontal scale (default 1.0)
	ScaleY       float64         // vertical scale (default 1.0)
	Opacity      float64         // 0.0 (transparent) .. 1.0 (opaque)
	ZIndex       int             // sibling ordering (higher is on top)
	Hidden       bool
	ClipsToBound bool
	Promotable   bool             // hint: eligible for direct DCP hardware plane scanout
	Color        color.RGBA       // solid fill when Backing == nil
	Backing      *dma.PixelBuffer // optional off-heap DMA pixel buffer
	Pixels       []byte           // optional linear BGRX/BGRA pixel buffer (host/software)
	Stride       int              // byte stride for Pixels
	Dirty        bool             // set when Backing pixels or geometry changed

	Parent    *Layer
	Sublayers []*Layer

	anims []Animation
}

// NewLayer creates a visible, opaque Layer with scale 1.0.
func NewLayer(name string, bounds image.Rectangle) *Layer {
	return &Layer{
		ID:      LayerID(nextLayerID.Add(1)),
		Name:    name,
		Bounds:  bounds,
		ScaleX:  1.0,
		ScaleY:  1.0,
		Opacity: 1.0,
		Dirty:   true,
	}
}

// AddSublayer attaches child to l.
func (l *Layer) AddSublayer(child *Layer) {
	if child.Parent != nil {
		child.Parent.RemoveSublayer(child)
	}
	child.Parent = l
	l.Sublayers = append(l.Sublayers, child)
	l.Dirty = true
}

// RemoveSublayer detaches child from l.
func (l *Layer) RemoveSublayer(child *Layer) {
	for i, s := range l.Sublayers {
		if s == child {
			l.Sublayers = append(l.Sublayers[:i], l.Sublayers[i+1:]...)
			child.Parent = nil
			l.Dirty = true
			return
		}
	}
}

// AddAnimation attaches an in-flight animation to l (zero-copy: only mutates
// presentation metadata, never redraws pixels).
func (l *Layer) AddAnimation(a Animation) {
	// Replace any existing animation on the same property.
	for i := range l.anims {
		if l.anims[i].Prop == a.Prop {
			l.anims[i] = a
			return
		}
	}
	l.anims = append(l.anims, a)
}

// RenderNode is an immutable snapshot of a Layer's evaluated Presentation state
// at a specific vsync timestamp. The compositor reads RenderNodes lock-free.
type RenderNode struct {
	ID           LayerID
	Name         string
	Frame        image.Rectangle // absolute screen-space destination rect
	SrcBounds    image.Rectangle // source rect within Backing
	Opacity      float64
	ZIndex       int
	ClipsToBound bool
	Promotable   bool
	Color        color.RGBA
	Backing      *dma.PixelBuffer
	Pixels       []byte
	Stride       int
	Dirty        bool
	Children     []*RenderNode
}

// Tree owns a root Layer, coordinates atomic Transactions, and produces
// immutable RenderNode snapshots for the compositor.
type Tree struct {
	mu      sync.Mutex
	root    *Layer
	version uint64
	notify  chan struct{}
}

// NewTree creates a Tree with the given root Layer.
func NewTree(root *Layer) *Tree {
	return &Tree{
		root:   root,
		notify: make(chan struct{}, 1),
	}
}

// Root returns the root Layer (access only inside Commit).
func (t *Tree) Root() *Layer { return t.root }

// Changes returns a channel signaled whenever Commit bumps the tree version.
func (t *Tree) Changes() <-chan struct{} { return t.notify }

// Commit executes fn atomically under the tree lock, bumps the transaction
// version, and notifies listeners (analogous to CATransaction.commit).
func (t *Tree) Commit(fn func(root *Layer)) uint64 {
	t.mu.Lock()
	if fn != nil {
		fn(t.root)
	}
	t.version++
	v := t.version
	t.mu.Unlock()

	select {
	case t.notify <- struct{}{}:
	default:
	}
	return v
}

// Snapshot evaluates the Presentation Tree at timestamp now and returns an
// immutable Render Tree plus whether any animations remain active.
func (t *Tree) Snapshot(now time.Time) (root *RenderNode, animating bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.root == nil || t.root.Hidden {
		return nil, false
	}
	return snapshotLayer(t.root, 0, 0, 1.0, 1.0, 1.0, now)
}

func snapshotLayer(l *Layer, parentX, parentY, parentSX, parentSY, parentOpacity float64, now time.Time) (*RenderNode, bool) {
	if l.Hidden {
		return nil, false
	}
	px, py := l.PosX, l.PosY
	sx, sy := l.ScaleX, l.ScaleY
	op := l.Opacity

	// Evaluate active animations and prune completed ones.
	var active bool
	kept := l.anims[:0]
	for _, a := range l.anims {
		v, done := a.Evaluate(now)
		switch a.Prop {
		case PropPosX:
			px = v
		case PropPosY:
			py = v
		case PropScaleX:
			sx = v
		case PropScaleY:
			sy = v
		case PropOpacity:
			op = v
		}
		if !done {
			kept = append(kept, a)
			active = true
		}
	}
	l.anims = kept

	effSX := parentSX * sx
	effSY := parentSY * sy
	effOp := clamp01(parentOpacity * op)
	absX := parentX + px*parentSX
	absY := parentY + py*parentSY

	w := int(math.Round(float64(l.Bounds.Dx()) * effSX))
	h := int(math.Round(float64(l.Bounds.Dy()) * effSY))
	x0 := int(math.Round(absX))
	y0 := int(math.Round(absY))

	node := &RenderNode{
		ID:           l.ID,
		Name:         l.Name,
		Frame:        image.Rect(x0, y0, x0+w, y0+h),
		SrcBounds:    l.Bounds,
		Opacity:      effOp,
		ZIndex:       l.ZIndex,
		ClipsToBound: l.ClipsToBound,
		Promotable:   l.Promotable,
		Color:        l.Color,
		Backing:      l.Backing,
		Pixels:       l.Pixels,
		Stride:       l.Stride,
		Dirty:        l.Dirty || active,
	}
	l.Dirty = false

	if len(l.Sublayers) > 0 {
		// Sort children by ZIndex stably so painter's order is deterministic.
		children := make([]*Layer, len(l.Sublayers))
		copy(children, l.Sublayers)
		sort.SliceStable(children, func(i, j int) bool {
			return children[i].ZIndex < children[j].ZIndex
		})
		node.Children = make([]*RenderNode, 0, len(children))
		for _, c := range children {
			cn, ca := snapshotLayer(c, absX, absY, effSX, effSY, effOp, now)
			if cn != nil {
				node.Children = append(node.Children, cn)
			}
			if ca {
				active = true
			}
		}
	}
	return node, active
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// DisplayLink drives a vsync-locked animation & composition loop.
// Feed it a hardware vsync channel (e.g. DCP swap-complete interrupts) or a
// fallback timer channel on Parallels/hosted.
type DisplayLink struct {
	vsync <-chan time.Time
}

// NewDisplayLink creates a DisplayLink synchronized to vsync.
func NewDisplayLink(vsync <-chan time.Time) *DisplayLink {
	return &DisplayLink{vsync: vsync}
}

// Run invokes onTick on every vsync tick until ctx is cancelled or onTick
// returns a non-nil error.
func (d *DisplayLink) Run(ctx context.Context, onTick func(now time.Time) error) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now, ok := <-d.vsync:
			if !ok {
				return nil
			}
			if err := onTick(now); err != nil {
				return err
			}
		}
	}
}
