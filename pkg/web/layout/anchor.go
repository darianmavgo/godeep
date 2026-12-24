package layout

import (
	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// Anchor is what stays where it is in the window when the page above it gets
// longer or shorter: CSS Scroll Anchoring.
type Anchor struct {
	node *dom.Node
	y    float64
	path []holder // node and what holds it, from the outside
}

type holder struct {
	node *dom.Node
	st   *css.Style
}

// Anchor is the first box of the page that is all in v, or the innermost of
// those that it cuts off.
func (b *Box) Anchor(v View) Anchor {
	var a Anchor
	if b == nil || v.Top <= 0 {
		return a
	}
	var path []holder
	var look func(b *Box) bool
	look = func(b *Box) bool {
		if b.Pinned || b.Style != nil && (b.Style.Position == "fixed" || b.Style.Position == "sticky" || b.Style.NoAnchor) {
			return false
		}
		named := b.Node != nil && !b.Anon && b.Node.Type == dom.TypeElement && b.Node.Parent != nil
		if named {
			path = append(path, holder{b.Node, b.Style})
			defer func() { path = path[:len(path)-1] }()
		}
		seen := b.H > 0 && b.W > 0 && b.Y < v.Top+v.H && b.Y+b.H > v.Top
		if seen && named {
			a = Anchor{b.Node, b.Y, append([]holder(nil), path...)}
			if b.Y >= v.Top && b.Y+b.H <= v.Top+v.H {
				return true
			}
		}
		if b.Style != nil && b.Style.Overflow == "hidden" {
			return seen && named
		}
		for _, c := range b.Children {
			if look(c) {
				return true
			}
		}
		return seen && named
	}
	look(b)
	return a
}

// Moved is how far down the anchor is from its place, now that the page is
// laid out as root. It is 0 if the page itself has moved it or what holds it.
func (a Anchor) Moved(root *Box) float64 {
	if a.node == nil || root == nil {
		return 0
	}
	at := make(map[*dom.Node]*css.Style, len(a.path))
	for _, h := range a.path {
		at[h.node] = h.st
	}
	by := 0.0
	var look func(b *Box) bool
	look = func(b *Box) bool {
		if b.Node != nil && !b.Anon {
			if was, ok := at[b.Node]; ok {
				if !samePlace(was, b.Style) {
					return true
				}
				if b.Node == a.node {
					by = b.Y - a.y
					return true
				}
			}
		}
		for _, c := range b.Children {
			if look(c) {
				return true
			}
		}
		return false
	}
	look(root)
	return by
}

// samePlace reports whether nothing in the styles of an element puts it, or
// what is in it, somewhere else.
func samePlace(a, b *css.Style) bool {
	return a == b || a != nil && b != nil && a.Position == b.Position && a.Top == b.Top && a.Bottom == b.Bottom &&
		a.Margin == b.Margin && a.Padding == b.Padding && a.Transform == b.Transform &&
		a.Width == b.Width && a.MinWidth == b.MinWidth && a.MaxWidth == b.MaxWidth &&
		a.Height == b.Height && a.MinHeight == b.MinHeight && a.MaxHeight == b.MaxHeight
}
