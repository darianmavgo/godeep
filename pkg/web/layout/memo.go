package layout

import (
	"math"
	"slices"
	"sync"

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
		room := e.atomRoom()
		e.appendText(n, n.Text, st, &room)
		for i := range room {
			room[i].node = parent(n)
		}
		w = slices.Clone(room)
		e.release(room)
		if e.wordsOf == nil {
			e.wordsOf = map[wordsKey][]atom{}
		}
		e.wordsOf[key] = w
	}
	return w
}

// rooms are lists that nobody uses now. They go from one layout to the next:
// an atom and a Run are some 200 bytes, and a page has one for each word.
type rooms struct {
	atoms [][]atom
	runs  [][]Run
}

var spareRooms = sync.Pool{New: func() any { return new(rooms) }}

// runRoom is an empty list for the runs of a line, which releaseRuns takes
// back.
func (e *engine) runRoom() []Run {
	if i := len(e.spare.runs) - 1; i >= 0 {
		room := e.spare.runs[i]
		e.spare.runs = e.spare.runs[:i]
		return room
	}
	return nil
}

func (e *engine) releaseRuns(runs []Run) {
	if cap(runs) > 0 {
		clear(runs[:cap(runs)]) // a line can have become shorter
		e.spare.runs = append(e.spare.runs, runs[:0])
	}
}

// atomRoom is an empty list that release takes back.
func (e *engine) atomRoom() []atom {
	if i := len(e.spare.atoms) - 1; i >= 0 {
		room := e.spare.atoms[i]
		e.spare.atoms = e.spare.atoms[:i]
		return room
	}
	return nil
}

func (e *engine) release(atoms []atom) {
	if cap(atoms) > 0 {
		clear(atoms)
		e.spare.atoms = append(e.spare.atoms, atoms[:0])
	}
}

// widthKey is what a width that n asks for is kept under. The box around n
// only matters if something in n goes by it.
func (e *engine) widthKey(n *dom.Node, cbW float64, least bool) intrKey {
	if !e.goesByRoom(n) {
		return intrKey{node: n, cbW: math.MinInt64, min: least}
	}
	return intrKey{node: n, cbW: int64(math.Round(cbW * 4)), min: least, inner: e.inner}
}

// part is what margins and padding in percent are parts of, in a box that is
// cbW wide: nothing while that box asks for its own width by what is in it.
func (e *engine) part(cbW float64) float64 {
	if e.inner {
		return 0
	}
	return cbW
}

// asksIn has what is asked for until the function it returns is called be
// about what is in a box whose own width is asked for.
func (e *engine) asksIn() func() {
	was := e.inner
	e.inner = true
	return func() { e.inner = was }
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
	part := css.Length.OfRoom
	return part(st.Width) || part(st.MinWidth) || part(st.MaxWidth) || part(st.FlexBasis) ||
		part(st.Margin[1]) || part(st.Margin[3]) || part(st.Padding[1]) || part(st.Padding[3])
}
