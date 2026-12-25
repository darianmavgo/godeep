package content

import (
	"math"
	"net/url"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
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
	_, y, _, _, ok = p.Rect(n)
	if !ok {
		return 0, false
	}
	y += p.scrollY
	space := func(n *dom.Node, of func(*css.Style) css.Length) {
		if st := p.Styles[n]; st != nil {
			if d, ok := css.Resolve(of(st), st.FontSize, p.view().H); ok {
				y -= d
			}
		}
	}
	space(n, func(st *css.Style) css.Length { return st.ScrollMargin })
	if root := p.Doc.First("html"); root != nil {
		space(root, func(st *css.Style) css.Length { return st.ScrollPad })
	}
	return math.Max(0, y), true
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
			if p.history != nil {
				p.steps = append(p.steps, HistoryStep{HistoryEntry: HistoryEntry{URL: p.URL}, Push: true, Y: p.scrollY})
			}
		}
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
