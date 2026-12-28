package content

import (
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
)

// Pictures and frames with loading=lazy load once they come near what the
// window shows, by the rules of Chromium 162 (LazyLoadMediaObserver,
// LazyLoadFrameObserver). A page that has all its pictures when it is loaded
// (without Options.AsyncImages) waits for none.

// lazyLoads are those of a page.
type lazyLoads struct {
	on      bool
	of      byNode[lazyLoad]
	waiting int // at most: some may be gone
	last    int
	// root is what the outermost window shows, from the corner of what this
	// page shows: for a page in a frame.
	root *rect
	// strict: a page of another origin than the outermost loads only what the
	// window shows.
	strict bool
}

type lazyLoad struct {
	started bool // it is no longer lazy, whatever its address becomes
	at      int  // its place among them
}

type rect struct{ x, y, w, h float64 }

// in is the part of r that is at most dx and dy away from s; ok is false if
// there is none.
func (r rect) in(s rect, dx, dy float64) (part rect, ok bool) {
	x, y := max(r.x, s.x-dx), max(r.y, s.y-dy)
	part = rect{x, y, min(r.x+r.w, s.x+s.w+dx) - x, min(r.y+r.h, s.y+s.h+dy) - y}
	return part, part.w >= 0 && part.h >= 0
}

// lazyMargins are how far from the window pictures and frames load, by the
// speed of the connection (lazyLoadingImageMarginPx… and
// lazyLoadingFrameMarginPx… in Chromium's settings.json5).
var lazyMargins = map[string][2]float64{
	"":        {3000, 4000},
	"offline": {8000, 8000},
	"slow-2g": {8000, 8000},
	"2g":      {6000, 6000},
	"3g":      {2500, 3500},
	"4g":      {1250, 2500},
}

func (p *Page) lazyMargin() [2]float64 {
	if p.fetcher != nil {
		if m, ok := lazyMargins[strings.ToLower(p.fetcher.Mode().Get("network_quality.effective_type"))]; ok {
			return m
		}
	}
	return lazyMargins[""]
}

// loadsLater reports whether the img or iframe n, which is to show src, is to
// wait until it comes near the window. lookForLazy loads it then.
func (p *Page) loadsLater(n *dom.Node, src string) bool {
	if !p.lazy.on || !isLazy(n) {
		return false
	}
	l, known := p.lazy.of.find(n)
	switch {
	case l.started:
		return false
	case n.Tag == "iframe":
		at, err := p.Resolve(src)
		if low := strings.ToLower(at); err != nil || p.hidden || !strings.HasPrefix(low, "http:") && !strings.HasPrefix(low, "https:") {
			return false
		}
	default:
		if key := resolveImageCacheKey(p.Base, src); key != "" {
			if _, ok := p.hadImages.Load(key); ok {
				return false
			}
		}
	}
	if !known {
		p.lazy.last++
		p.lazy.waiting++
		p.lazy.of.put(n, lazyLoad{at: p.lazy.last})
	}
	return true
}

// lazyChanged is for an element whose loading attribute is another one.
func (p *Page) lazyChanged(n *dom.Node) {
	if l, ok := p.lazy.of.find(n); ok && !l.started && !isLazy(n) {
		p.startLazy([]*dom.Node{n})
	}
}

// notLazy has the iframe n not wait for its address any more: it goes to another.
func (p *Page) notLazy(n *dom.Node) {
	if l, ok := p.lazy.of.find(n); ok && !l.started {
		delete(p.lazy.of.m, nodeKey(n))
		p.lazy.waiting--
	}
}

// lookForLazy loads what has come near the window, if the layout is as it
// should be. It tells whether something still waits.
func (p *Page) lookForLazy() bool {
	if p.lazy.waiting == 0 || p.hidden || p.frameName != nil && p.lazy.root == nil || p.lastBox == nil || p.boxDirty || p.stylesDirty {
		return p.lazy.waiting > 0
	}
	margin := p.lazyMargin()
	if p.lazy.strict {
		margin = [2]float64{}
	}
	w, h, _, _ := p.Viewport()
	shown := rect{0, 0, w, h}
	type found struct {
		n  *dom.Node
		at int
	}
	var due []found
	p.lazy.waiting = 0
	for ref, l := range p.lazy.of.m {
		n := ref.Value()
		if n == nil || l.started {
			continue
		}
		p.lazy.waiting++
		x, y, w, h, ok := p.Rect(n)
		if !ok {
			continue
		}
		r, dx, dy := rect{x, y, w, h}, margin[0]/2, margin[0]
		if n.Tag == "iframe" {
			dx, dy = margin[1], margin[1]
		}
		if r, ok = p.unscrolled(n, r, dx, dy); ok {
			r, ok = r.in(shown, dx, dy)
		}
		if ok && p.lazy.root != nil {
			_, ok = r.in(*p.lazy.root, dx, dy)
		}
		if ok {
			due = append(due, found{n, l.at})
		}
	}
	slices.SortFunc(due, func(a, b found) int { return a.at - b.at })
	nodes := make([]*dom.Node, len(due))
	for i, d := range due {
		nodes[i] = d.n
	}
	p.startLazy(nodes)
	return p.lazy.waiting > 0
}

// unscrolled is what the boxes around n that cut off what doesn't fit leave of
// its box r. Those that scroll have a margin of dx and dy.
func (p *Page) unscrolled(n *dom.Node, r rect, dx, dy float64) (part rect, ok bool) {
	place := ""
	if st := p.Styles[n]; st != nil {
		place = st.Position
	}
	for up := n.Up(); up != nil && up.Tag != "body" && up.Tag != "html" && place != "fixed"; up = up.Up() {
		st := p.Styles[up]
		if st == nil || place == "absolute" && (st.Position == "static" || st.Position == "") {
			continue // it isn't in there
		}
		place = st.Position
		if st.Overflow == "visible" || st.Overflow == "" {
			continue
		}
		x, y, w, h, ok := p.Rect(up)
		if !ok {
			continue
		}
		mx, my := dx, dy
		if st.OverflowX == "clip" || st.OverflowY == "clip" {
			mx, my = 0, 0
		}
		if r, ok = r.in(rect{x, y, w, h}, mx, my); !ok {
			return r, false
		}
	}
	return r, true
}

func (p *Page) startLazy(nodes []*dom.Node) {
	var jobs []*imageJob
	for _, n := range nodes {
		p.lazy.waiting = max(0, p.lazy.waiting-1)
		p.lazy.of.put(n, lazyLoad{started: true})
		switch {
		case n.Tag == "iframe":
			p.handleIframeResource(n)
			delete(p.lazy.of.m, nodeKey(n)) // another address waits again
		case p.Runtime != nil:
			p.loadScriptImage(n, false)
		default:
			if src := p.choosePicture(n); src != "" {
				jobs = append(jobs, &imageJob{ref: src, from: p.from(n), nodes: []*dom.Node{n}})
			}
		}
	}
	if len(jobs) > 0 {
		p.startAsyncImages(p.load, jobs, p.onUpdate)
	}
}

// setRoot tells the page in frame n, which is at x and y of what p shows, how
// much of it the window shows.
func (p *Page) setRoot(n *dom.Node, f *frame, x, y float64, ok bool) {
	in := f.page
	in.lazy.strict = p.lazy.strict || !p.ownFrame(n, f.src)
	if !ok {
		in.lazy.root = &rect{-1e9, -1e9, 0, 0}
		return
	}
	r := rect{0, 0, p.viewportW, p.viewportH}
	if p.lazy.root != nil {
		r = *p.lazy.root
	}
	r.x, r.y = r.x-x, r.y-y
	in.lazy.root = &r
}

// autoSize is how wide a lazy picture is laid out, for a sizes attribute that
// starts with auto; 0 if that isn't so.
func (p *Page) autoSize(n *dom.Node, sizes string) float64 {
	first, _, _ := strings.Cut(sizes, ",")
	if !strings.EqualFold(strings.TrimSpace(first), "auto") || !p.lazy.on || !isLazy(n) || p.lastBox == nil || p.boxDirty || p.stylesDirty {
		return 0
	}
	w, _ := p.frameSize(n)
	return w
}
