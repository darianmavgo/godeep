package content

import (
	"math"
	"net/url"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
)

// target is the element that the fragment frag of an address means, nil if
// there is none. top is set for the start of the page.
func (p *Page) target(frag string) (n *dom.Node, top bool) {
	if p.Doc == nil {
		return nil, false
	}
	named := func(name string) *dom.Node {
		if n := p.Doc.ByID(name); n != nil {
			return n
		}
		var walk func(*dom.Node) *dom.Node
		walk = func(n *dom.Node) *dom.Node {
			if n.Type == dom.TypeElement && n.Tag == "a" && n.Get("name") == name {
				return n
			}
			for _, c := range n.Children {
				if f := walk(c); f != nil {
					return f
				}
			}
			return nil
		}
		return walk(p.Doc)
	}
	if frag == "" {
		return nil, true
	}
	if n = named(frag); n == nil {
		if s, err := url.PathUnescape(frag); err == nil && s != frag {
			n, frag = named(s), s
		}
	}
	return n, n == nil && strings.EqualFold(frag, "top")
}

// markTarget makes what the fragment of the page's address means match :target.
func (p *Page) markTarget() (n *dom.Node, top bool) {
	n, top = p.target(p.Fragment())
	p.setTarget(n)
	return n, top
}

func (p *Page) setTarget(n *dom.Node) {
	var is []*dom.Node
	if n != nil {
		is = []*dom.Node{n}
	}
	p.targeted = p.setState(dom.Target, p.targeted, is)
}

// ScrollForFragment is how far down the window shows what frag means at its
// top, and makes that match :target.
func (p *Page) ScrollForFragment(frag string) (y float64, ok bool) {
	n, top := p.target(frag)
	p.setTarget(n)
	if n == nil {
		return 0, top
	}
	up := p.showInside(n)
	_, y, _, _, ok = p.Rect(n)
	if !ok {
		return 0, false
	}
	y += p.scrollY - up
	y -= p.ScrollRoom(n, false)[0]
	if root := p.Doc.First("html"); root != nil {
		y -= p.ScrollRoom(root, true)[0]
	}
	_, y = p.Snapped(p.Doc, "xy", p.scrollX, math.Max(0, y))
	return y, true
}

// goToFragment makes frag the end of the page's address, as a link to it does.
func (p *Page) goToFragment(frag string, link *dom.Node) (y float64, ok bool) {
	if p.Runtime != nil {
		id := 0
		if link != nil && p.JSDOM != nil {
			id = p.JSDOM.ID(link)
		}
		if v, err := p.Runtime.Call("__goToHash", "#"+frag, id); err == nil && v == false {
			return 0, false // a script has seen to it
		}
	} else if base, _, _ := strings.Cut(p.URL, "#"); base != "" {
		if u, err := url.Parse(base + "#" + frag); err == nil && u.String() != p.URL {
			p.URL, p.Base, p.URLDirty = u.String(), u, true
			if p.win != nil {
				p.win.moved(p)
			}
			if p.history != nil {
				p.steps = append(p.steps, HistoryStep{HistoryEntry: HistoryEntry{URL: p.URL}, Push: true, Y: p.scrollY})
			}
		}
		p.tellWithin("fragment", "")
	}
	return p.ScrollForFragment(frag)
}

// Fragment is the fragment in the page's address, as it is written there.
func (p *Page) Fragment() string {
	_, frag, _ := strings.Cut(p.URL, "#")
	return frag
}

// focusFragment gives the focus, which was has, to what frag means. If that
// can't take it, nothing has it then.
func (p *Page) focusFragment(frag string, was *dom.Node, res *ClickResult) {
	n, _ := p.target(frag)
	if n == nil {
		return
	}
	if !takesFocus(n) {
		n = nil
	}
	if n != was {
		p.dispatchFocus(was, n)
		res.Focus, res.Blur, res.Changed = n, n == nil, true
	}
}

// showInside scrolls the boxes that n is in so that n is at their top. It
// returns how much further up n will be when those that go smoothly are there.
func (p *Page) showInside(n *dom.Node) (up float64) {
	room, left := p.ScrollRoom(n, false), 0.0
	for in := n.Up(); in != nil; in = in.Up() {
		ix := p.boxIndex()
		b := ix.Box(in)
		if can, _, _ := b.Scrollable(); !can {
			continue
		}
		x, y, w, _, ok := p.Rect(n)
		bx, by, _, _, okIn := p.Rect(in)
		if !ok || !okIn {
			return up
		}
		pad, at := p.ScrollRoom(in, true), b.Scrolled
		lo := bx + b.BorderW[3] + pad[3]
		hi := bx + b.W - b.BorderW[1] - pad[1]
		from, to := x-left-room[3], x-left+w+room[1]
		goal := at
		if (from < lo || to > hi) && (from > lo || to < hi) {
			if (from < lo) == (to-from <= hi-lo) {
				goal[0] += from - lo
			} else {
				goal[0] += to - hi
			}
		}
		goal[1] += y - up - room[0] - (by + b.BorderW[0] + pad[0])
		least, most := b.ScrollLimits()
		goal = [2]float64{max(least[0], min(goal[0], most[0])), max(least[1], min(goal[1], most[1]))}
		goal[0], goal[1] = p.Snapped(in, "xy", goal[0], goal[1])
		if goal != at && p.ComputedStyle(in, "scroll-behavior") == "smooth" && p.Glide(in, goal[0], goal[1]) {
			left, up = left+goal[0]-at[0], up+goal[1]-at[1]
			continue
		}
		p.ScrollElement(in, goal[0], goal[1])
	}
	return up
}
