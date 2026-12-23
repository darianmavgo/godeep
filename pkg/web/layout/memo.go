package layout

import (
	"math"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// A layout asks for the same things many times: a grid in a grid asks how wide
// its text is once for each of them, and once more to put it on lines. What
// can't change while a page is laid out is worked out once.

type wordsKey struct {
	node *dom.Node
	st   *css.Style
}

// words is the text node n in pieces. They aren't to be changed.
func (e *engine) words(n *dom.Node, st *css.Style) []atom {
	key := wordsKey{n, st}
	w, ok := e.wordsOf[key]
	if !ok {
		e.appendText(n.Text, st, &w)
		for i := range w {
			w[i].node = n.Parent
		}
		if e.wordsOf == nil {
			e.wordsOf = map[wordsKey][]atom{}
		}
		e.wordsOf[key] = w
	}
	return w
}

// atomRoom is an empty list that release takes back.
func (e *engine) atomRoom() []atom {
	if i := len(e.spare) - 1; i >= 0 {
		room := e.spare[i]
		e.spare = e.spare[:i]
		return room
	}
	return nil
}

func (e *engine) release(atoms []atom) {
	if cap(atoms) > 0 {
		clear(atoms)
		e.spare = append(e.spare, atoms[:0])
	}
}

// widthKey is what a width that n asks for is kept under. The box around n
// only matters if something in n goes by it.
func (e *engine) widthKey(n *dom.Node, cbW float64, least bool) intrKey {
	if !e.goesByRoom(n) {
		return intrKey{node: n, cbW: math.MinInt64, min: least}
	}
	return intrKey{node: n, cbW: int64(math.Round(cbW * 4)), min: least}
}

// goesByRoom reports whether the widths n or something in it asks for are
// parts of the box around it.
func (e *engine) goesByRoom(n *dom.Node) bool {
	if v, ok := e.byRoom[n]; ok {
		return v
	}
	v := e.asksRoom(n)
	if !v {
		for _, c := range e.composedChildren(n) {
			if c.Type == dom.TypeElement && e.goesByRoom(c) {
				v = true
				break
			}
		}
	}
	if e.byRoom == nil {
		e.byRoom = map[*dom.Node]bool{}
	}
	e.byRoom[n] = v
	return v
}

func (e *engine) asksRoom(n *dom.Node) bool {
	if n.Tag == "svg" {
		return true // without a width it is no wider than the box
	}
	st := e.style(n)
	if st.Display == "none" {
		return false
	}
	part := func(l css.Length) bool {
		return l.Unit == css.UnitPercent || l.Unit == css.UnitCalc && strings.Contains(l.Expr, "%")
	}
	return part(st.Width) || part(st.MinWidth) || part(st.MaxWidth) || part(st.FlexBasis) ||
		part(st.Margin[1]) || part(st.Margin[3]) || part(st.Padding[1]) || part(st.Padding[3])
}
