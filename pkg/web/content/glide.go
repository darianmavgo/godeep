package content

import (
	"math"
	"slices"
	"time"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
)

// glide is a smooth scroll that a script or scroll-behavior asks for, as
// Chromium 162's ProgrammaticScrollAnimator has it.
type glide struct {
	id       int
	of       *dom.Node // a box, or the document
	from, to [2]float64
	start    time.Time // zero until the first step
}

var glideEase, _ = css.ParseEase("cubic-bezier(0.4, 0, 0, 1)")

// longestGlide is reached with 8100 px.
const longestGlide = 1500 * time.Millisecond

// time is how long the glide takes: the square root of its way, in 60ths of a second.
func (g *glide) time() time.Duration {
	way := max(math.Abs(g.to[0]-g.from[0]), math.Abs(g.to[1]-g.from[1]))
	return min(time.Duration(math.Sqrt(way)/60*float64(time.Second)), longestGlide)
}

// at is where it is after d.
func (g *glide) at(d time.Duration) [2]float64 {
	whole := g.time()
	if d >= whole {
		return g.to
	}
	by := glideEase.At(float64(d) / float64(whole))
	return [2]float64{math.Round(g.from[0] + by*(g.to[0]-g.from[0])), math.Round(g.from[1] + by*(g.to[1]-g.from[1]))}
}

func (p *Page) glideOf(n *dom.Node) *glide {
	if i := slices.IndexFunc(p.scroll.glide, func(g *glide) bool { return g.of == n }); i >= 0 {
		return p.scroll.glide[i]
	}
	return nil
}

// scrolledTo is where n, a box or the document, is scrolled to, and the
// least and the greatest that it can be.
func (p *Page) scrolledTo(n *dom.Node) (at [2]float64, can [2][2]float64, ok bool) {
	b := p.boxIndex().Box(n)
	if n == p.Doc {
		if p.lastBox == nil {
			return at, can, false
		}
		w, h := p.lastBox.Extent()
		vw, vh, x, y := p.Viewport()
		return [2]float64{x, y}, [2][2]float64{1: {max(0, w-vw), max(0, h-vh)}}, true
	}
	if b == nil || !b.Scrolls() {
		return at, can, false
	}
	can[0], can[1] = b.ScrollLimits()
	return b.Scrolled, can, true
}

// Glide scrolls n, a box or the document, to x, y smoothly. It reports false if
// that is to be done at once.
func (p *Page) Glide(n *dom.Node, x, y float64) bool {
	if css.ReducedMotion() || p.Runtime == nil || p.hidden || math.IsNaN(x) || math.IsNaN(y) {
		return false
	}
	at, can, ok := p.scrolledTo(n)
	if !ok {
		return false
	}
	to := [2]float64{max(can[0][0], min(x, can[1][0])), max(can[0][1], min(y, can[1][1]))}
	p.chosenBy(n)
	p.scroll.glides++
	if g := p.glideOf(n); g != nil && g.to == to {
		p.glided(g, true)
		g.id = p.scroll.glides
		return true
	}
	if to == at {
		p.StopGlide(n)
		return true
	}
	p.dropGlide(n)
	if n == p.scroll.wheel {
		p.scroll.going = false
	}
	p.scroll.glide = append(p.scroll.glide, &glide{id: p.scroll.glides, of: n, to: to})
	return true
}

// GoesTo is where what is in n is or is on its way to, and the id of the way, 0
// for none.
func (p *Page) GoesTo(n *dom.Node) (x, y float64, id int) {
	if g := p.glideOf(n); g != nil {
		return g.to[0], g.to[1], g.id
	}
	at, _, _ := p.scrolledTo(n)
	return at[0], at[1], 0
}

// glided notes for the scripts that g is over. cut: something else came between.
func (p *Page) glided(g *glide, cut bool) {
	p.scroll.over = append(p.scroll.over, [2]any{g.id, cut})
}

func (p *Page) dropGlide(n *dom.Node) {
	if g := p.glideOf(n); g != nil {
		p.glided(g, true)
	}
	p.scroll.glide = slices.DeleteFunc(p.scroll.glide, func(g *glide) bool { return g.of == n })
}

// StopGlide ends the smooth scrolling of n where it is, nil for the window:
// something else scrolls it.
func (p *Page) StopGlide(n *dom.Node) {
	if p == nil {
		return
	}
	if n == nil {
		n = p.Doc
	}
	if p.glideOf(n) == nil {
		return
	}
	p.dropGlide(n)
	p.scroll.ends = slices.DeleteFunc(p.scroll.ends, func(e scrollEnd) bool { return e.of == n })
}

// stepGlides moves what scrolls smoothly to where it is now. It returns how long
// until the next step, 0 for none.
func (p *Page) stepGlides(now time.Time) (wait time.Duration) {
	for _, g := range slices.Clone(p.scroll.glide) {
		at, _, ok := p.scrolledTo(g.of)
		if !ok {
			p.StopGlide(g.of)
			continue
		}
		if g.start.IsZero() {
			g.start, g.from = now, at
		}
		d := now.Sub(g.start)
		to := g.at(d)
		if d >= g.time() {
			p.glided(g, false) // the first word counts
			p.dropGlide(g.of)
			p.scroll.jumps = append(p.scroll.jumps, g.of)
			// It may have been there already, as it was rounded.
			p.scroll.ends = slices.DeleteFunc(p.scroll.ends, func(e scrollEnd) bool { return e.of == g.of })
			p.scroll.ends = append(p.scroll.ends, scrollEnd{of: g.of, at: now})
		} else {
			wait = 16 * time.Millisecond
		}
		if to == at {
			continue
		}
		if g.of == p.Doc {
			p.ScrollTo(to[0], to[1])
			p.scroll.asked = &[2]float64{to[0], to[1]}
		} else if p.scrollBox(g.of, to[0], to[1]) {
			p.frameDirty = true
		}
	}
	over := p.scroll.over
	p.scroll.over = nil
	for _, g := range over {
		_, _ = p.Runtime.Call("__glided", g[0], g[1])
	}
	return wait
}

// showAt has the window show what is at y of the document, for a fragment. It
// returns y if that is to be done at once.
func (p *Page) showAt(y float64) *float64 {
	if root := p.Doc.First("html"); root != nil && p.ComputedStyle(root, "scroll-behavior") == "smooth" && p.Glide(p.Doc, p.scrollX, y) {
		return nil
	}
	return &y
}
