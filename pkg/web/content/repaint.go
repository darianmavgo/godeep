package content

import (
	"image"
	"slices"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
)

// surroundings are the parts of the page that elements were drawn in before
// their styles changed.
type surroundings struct {
	nodes      []*dom.Node // what holds them, or they themselves
	was        []image.Rectangle
	unknown    bool
	docW, docH float64
}

// most is how many elements may change for it to be worth looking where.
const most = 100

// look notes where the elements in res are, before the layout changes. It is
// nil if all of the page is to be painted again.
func (p *Page) look(res *css.Result) *surroundings {
	if !p.motions.shown || p.frameDirty || p.boxDirty || p.lastBox == nil || p.lastBox.Node == nil || p.MenuOpen() || p.bubble != nil ||
		len(res.Nodes) > most || p.svgUses && slices.ContainsFunc(res.Drawn, isSharedSVGNode) {
		return nil
	}
	s := &surroundings{}
	s.docW, s.docH = p.lastBox.Extent()
	for _, n := range res.Nodes {
		if s.add(p, n); s.unknown {
			return nil
		}
	}
	return s
}

// add notes where n is, or the box that n is in.
func (s *surroundings) add(p *Page, n *dom.Node) {
	if s == nil || s.unknown {
		return
	}
	ix := p.oldIndex()
	for ; n != nil && n.Tag != "body" && n.Tag != "html"; n = n.Up() {
		for _, had := range s.nodes {
			if had == n {
				return
			}
		}
		if svgPart(n) || ix.Whole(n) == nil {
			continue
		}
		r, ok := p.reach(mover{n: n})
		if !ok {
			break
		}
		s.nodes, s.was = append(s.nodes, n), append(s.was, r)
		return
	}
	s.unknown = true // the background of these is that of the page
}

// repaint has only the parts painted again in which something may look
// different from what s has seen. It reports false if that isn't enough.
func (p *Page) repaint(s *surroundings) bool {
	if s == nil || s.unknown || p.boxDirty || p.frameDirty || p.shifted != 0 {
		return false
	}
	if w, h := p.lastBox.Extent(); w != s.docW || h != s.docH {
		return false
	}
	is := make([]image.Rectangle, len(s.nodes))
	for i, n := range s.nodes {
		if p.oldIndex().Whole(n) == nil {
			return false
		}
		is[i], _ = p.reach(mover{n: n})
	}
	view := p.windowPart()
	for i := range is {
		for _, r := range [2]image.Rectangle{s.was[i], is[i]} {
			if r = r.Intersect(view); !r.Empty() {
				p.motions.moved(r)
			}
		}
	}
	p.motions.restyled, p.motions.stale = true, true
	return true
}

// TakeRestyled reports whether something looks different since the last call
// that TakeMoved tells of only as far as the window shows it.
func (p *Page) TakeRestyled() bool {
	if p == nil {
		return false
	}
	was := p.motions.stale
	p.motions.stale = false
	return was
}

func (p *Page) noteDirty(why string) {
	if p != nil && p.dirtyWhy == "" {
		p.dirtyWhy = why
	}
}

// TakeDirtyWhy returns the first reason the page was marked for a full repaint
// since the previous call and clears it.
func (p *Page) TakeDirtyWhy() string {
	if p == nil {
		return ""
	}
	w := p.dirtyWhy
	p.dirtyWhy = ""
	return w
}
