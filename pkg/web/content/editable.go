package content

import (
	"image/color"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/darianmavgo/gomium/web/dom"
)

// Parts of the page that the person can edit (contenteditable). What the keys
// do to the document is in js/prelude/23_edit.js; here are the places that a
// caret can stand at and how it moves between them.

// EditHost is the element that n is edited in: the outermost one that is
// editable around it, or nil.
func EditHost(n *dom.Node) (host *dom.Node) {
	for ; n != nil; n = n.Parent {
		switch {
		case n.EditContext:
			host = n
		case n.Type == dom.TypeElement && n.HasAttr("contenteditable"):
			switch strings.ToLower(n.Get("contenteditable")) {
			case "", "true", "plaintext-only":
				host = n
			case "false":
				return host
			}
		case n.Type != dom.TypeElement && n.Parent == nil && n.Get("designmode") == "on": // set by a script
			return n.First("body")
		}
	}
	return host
}

// TakesText reports whether n is written in: a field, or a part of the page.
func TakesText(n *dom.Node) bool {
	return isEditableNode(n) || n != nil && (n.EditContext || EditHost(n) == n)
}

// area is what is known of the caret in the part of the page that is edited.
type area struct {
	across float64 // where it goes up and down, while it does
	along  bool
	up     bool // it is at the end of a line that goes on
	reveal bool // it has moved: scroll to it
	x, y   float64
	h      float64 // 0 if it doesn't show
}

// stops are the places in an element that a caret can stand at: before, between
// and after the characters that show. A paragraph ends with '\n', and what is
// no text is U+FFFC.
type stops struct {
	p             *Page
	text          []rune
	before, after []point
	blank         map[int]blank // the lines without anything
	enter, leave  map[*dom.Node]int
	places        placer
}

// blank is a line without anything, the number nth of its block.
type blank struct {
	at    point
	block *dom.Node
	nth   int
}

func (p *Page) stopsOf(root *dom.Node) *stops {
	s := &stops{p: p, blank: map[int]blank{}, enter: map[*dom.Node]int{}, leave: map[*dom.Node]int{}, places: placer{p: p}}
	begun, pending, soft := false, false, false // whether the line has something, a break is due, the last is white space that may go
	count := map[*dom.Node]int{}
	end := func() {
		if soft {
			n := len(s.text) - 1
			s.text, s.before, s.after = s.text[:n], s.before[:n], s.after[:n]
		}
		pending = pending || begun
		begun, soft = false, false
	}
	due := func() {
		if pending {
			s.text, s.before, s.after = append(s.text, '\n'), append(s.before, point{}), append(s.after, point{})
		}
		pending, begun = false, true
	}
	add := func(r rune, a, b point) {
		due()
		s.text, s.before, s.after = append(s.text, r), append(s.before, a), append(s.after, b)
	}
	here := func() int {
		if pending {
			return len(s.text) + 1
		}
		return len(s.text)
	}
	// newline ends the line at a <br> or a line break that shows.
	newline := func(at point, block *dom.Node) {
		if !begun {
			due()
			s.blank[len(s.text)] = blank{at, block, count[block]}
			count[block]++
		}
		end()
	}
	var visit func(n, block *dom.Node)
	visit = func(n, block *dom.Node) {
		for i, c := range n.Children {
			s.enter[c] = here()
			if c.Type == dom.TypeText {
				st := p.Styles[n]
				if st == nil || st.Visibility == "hidden" {
					continue
				}
				keep, lines := p.keepsSpace(n)
				off := 0
				for _, r := range c.Text {
					to := off + max(utf16.RuneLen(r), 1)
					a, b := point{c, off}, point{c, to}
					off = to
					switch {
					case r == '\n' && lines:
						newline(a, block)
					case !keep && unicode.IsSpace(r) && r != '\u00a0' && r != '\u0085':
						if begun && !soft {
							add(' ', a, b)
							soft = true
						}
					case ignorableRune(r) && begun:
						// It belongs to the character before.
						if k := len(s.after) - 1; k >= 0 && !soft {
							s.after[k] = b
						}
					default:
						add(r, a, b)
						soft = false
					}
				}
				s.leave[c] = len(s.text)
				continue
			}
			st := p.Styles[c]
			if c.Type != dom.TypeElement || st == nil || st.Display == "none" {
				s.leave[c] = len(s.text)
				continue
			}
			a, b := point{n, i}, point{n, i + 1}
			if c.Tag == "br" {
				newline(a, block)
				s.leave[c] = here()
				continue
			}
			inline := p.inline(c)
			if !inline {
				end()
				s.enter[c] = here()
			}
			switch {
			case isAtom(c):
				add('\ufffc', a, b)
				soft = false
			case inline:
				visit(c, block)
			default:
				visit(c, c)
			}
			s.leave[c] = len(s.text)
			if !inline {
				end()
			}
		}
	}
	visit(root, root)
	end()
	s.leave[root] = len(s.text)
	if len(s.text) == 0 && len(s.blank) == 0 {
		s.blank[0] = blank{point{root, 0}, root, 0}
	}
	return s
}

func ignorableRune(r rune) bool { return r == '\ufeff' || r == '\u200d' || r >= 0xfe00 && r <= 0xfe0f }

// isAtom reports whether the caret goes over n as over one character.
func isAtom(n *dom.Node) bool {
	switch n.Tag {
	case "img", "input", "button", "select", "textarea", "video", "audio", "canvas", "svg", "iframe", "hr", "object", "embed":
		return true
	}
	return strings.EqualFold(n.Get("contenteditable"), "false")
}

// at is the place number i.
func (s *stops) at(i int) point {
	i = max(0, min(i, len(s.text)))
	if b, ok := s.blank[i]; ok {
		return b.at
	}
	if i > 0 && s.text[i-1] != '\n' {
		return s.after[i-1]
	}
	if i < len(s.text) && s.text[i] != '\n' {
		return s.before[i]
	}
	return point{}
}

// index is the number of a place, or of the one after it.
func (s *stops) index(q point) int {
	for i, b := range s.blank {
		if b.at == q {
			return i
		}
	}
	if q.n == nil {
		return 0
	}
	if q.n.Type != dom.TypeText {
		if q.off < len(q.n.Children) {
			if i, ok := s.enter[q.n.Children[q.off]]; ok {
				return min(i, len(s.text))
			}
		}
		return min(s.leave[q.n], len(s.text))
	}
	last := -1
	for i := range s.text {
		if s.after[i] == q {
			return i + 1
		}
		if s.before[i].n == q.n && s.before[i].off >= q.off {
			return i
		}
		if s.after[i].n == q.n {
			last = i + 1
		}
	}
	if last >= 0 {
		return last
	}
	return min(s.enter[q.n], len(s.text))
}

// rect is where the caret is at the place number i.
func (s *stops) rect(i int, up bool) (x, y, h float64, ok bool) {
	ix := s.p.boxIndex()
	if b, blank := s.blank[i]; blank {
		box := ix.Box(b.block)
		if box == nil {
			return 0, 0, 0, false
		}
		x, top, w := box.Content()
		room := box.ContentH
		if ln, ok := box.BlankLine(b.nth); ok {
			top, room = ln.Y, ln.H
		}
		y, h = top, room
		st := s.p.Styles[b.block]
		if st != nil {
			if letters := math.Ceil(st.FontSize * 1.15); letters < room { // as high as most fonts are
				y, h = top+(room-letters)/2, letters
			}
			switch {
			case st.TextAlign == "center":
				x += w / 2
			case st.TextAlign == "right" || st.TextAlign == "end" || st.RTL && st.TextAlign != "left":
				x += w - 1
			}
		}
		return x, y, h, true
	}
	q, k, ahead := s.at(i), i-1, false
	if i == 0 || s.text[i-1] == '\n' {
		k, ahead = i, true
	}
	if q.n == nil {
		return 0, 0, 0, false
	}
	if q.n.Type == dom.TypeText {
		return ix.CaretAt(q.n.Parent, s.places.of(q.n, q.off), up)
	}
	if b := s.before[k]; b.off < len(b.n.Children) { // beside a picture
		if x, y, w, h, ok := ix.NodeRect(b.n.Children[b.off]); ok {
			if !ahead {
				x += w
			}
			return x, y, h, true
		}
	}
	return 0, 0, 0, false
}

// nearest is the place on the line of the place number i that is nearest to x.
func (s *stops) nearest(i int, x float64) (best int, up bool) {
	x0, y, h, _ := s.rect(i, false)
	best, way := i, math.Abs(x0-x)
	for _, step := range []int{-1, 1} {
		for j := i + step; j >= 0 && j <= len(s.text); j += step {
			xj, yj, hj, ok := s.rect(j, false)
			if !ok || yj+hj/2 < y || yj+hj/2 > y+h {
				if ok && step > 0 { // the end of a line that goes on
					if xj, yj, hj, ok = s.rect(j, true); ok && yj+hj/2 >= y && yj+hj/2 <= y+h && math.Abs(xj-x) < way {
						return j, true
					}
				}
				break
			}
			if math.Abs(xj-x) < way {
				best, way = j, math.Abs(xj-x)
			}
		}
	}
	return best, false
}

// EditMove is where a caret at the place off in n goes: "left", "right",
// "wordleft", "wordright", "up", "down", "home", "end", "top", "bottom",
// "paragraphstart", "paragraphend", or "here" for the place that is its own. It
// stays in root.
func (p *Page) EditMove(root, n *dom.Node, off int, how string) (*dom.Node, int) {
	if root == nil || n == nil {
		return n, off
	}
	if p.LayoutBox(p.viewportW, p.lastFocused) == nil {
		return n, off
	}
	s := p.stopsOf(root)
	i := s.index(point{n, off})
	a := &p.area
	wasUp, along := a.up, a.along
	a.up, a.along = false, false
	end := len(s.text)
	switch how {
	case "left":
		i = charBefore(s.text, i)
	case "right":
		i = charAfter(s.text, i)
	case "wordleft":
		i = wordBefore(s.text, i)
	case "wordright":
		i = wordAfter(s.text, i)
	case "top":
		i = 0
	case "bottom":
		i = end
	case "paragraphstart":
		for i > 0 && s.text[i-1] != '\n' {
			i--
		}
	case "paragraphend":
		for i < end && s.text[i] != '\n' {
			i++
		}
	case "up", "down", "home", "end":
		x, y, h, ok := s.rect(i, wasUp)
		if !ok {
			break
		}
		switch how {
		case "home":
			for i > 0 && s.text[i-1] != '\n' {
				_, yj, hj, ok := s.rect(i-1, false)
				if !ok || yj+hj <= y+h/4 {
					break
				}
				i--
			}
		case "end":
			for i < end && s.text[i] != '\n' {
				if _, yj, _, ok := s.rect(i+1, true); !ok || yj >= y+h*3/4 {
					break
				}
				i++
			}
			if _, yj, _, ok := s.rect(i, false); ok && yj >= y+h*3/4 {
				a.up = true
			}
		default:
			if !along {
				a.across = x
			}
			a.along = true
			step := 1
			if how == "up" {
				step = -1
			}
			to := -1
			for j := i + step; j >= 0 && j <= end; j += step {
				if _, yj, hj, ok := s.rect(j, false); ok && (step > 0 && yj+hj/2 > y+h || step < 0 && yj+hj/2 < y) {
					to = j
					break
				}
			}
			if to < 0 {
				if i = 0; step > 0 {
					i = end
				}
			} else {
				i, a.up = s.nearest(to, a.across)
			}
		}
	}
	a.reveal = true
	if q := s.at(i); q.n != nil {
		return q.n, q.off
	}
	return n, off
}

// areaCaret notes where the caret of the part that is edited is.
func (p *Page) areaCaret() {
	a := &p.area
	a.h = 0
	host := p.lastFocused
	if host == nil {
		host = p.FocusedByScript()
	}
	at := p.sel.focus
	if host == nil || host.Tag == "canvas" || at.n == nil || EditHost(host) != host {
		return
	}
	if !contains(p.Doc, at.n) { // a script has replaced what it was in
		at = point{host, 0}
	} else if at != p.sel.anchor || !contains(host, at.n) {
		return
	}
	s := p.stopsOf(host)
	i := s.index(at)
	x, y, h, ok := s.rect(i, a.up)
	if !ok {
		return
	}
	if a.reveal {
		a.reveal = false
		for n := at.n; n != nil && n != p.Doc; n = n.Up() {
			b := p.boxIndex().Box(n)
			if b == nil || !b.Clips() || n.Tag == "body" || n.Tag == "html" {
				continue
			}
			dy := min(0, y-b.Y-b.BorderW[0]) + max(0, y+h-b.Y-b.H+b.BorderW[2])
			dx := min(0, x-b.X-b.BorderW[3]) + max(0, x+1-b.X-b.W+b.BorderW[1])
			if (dx != 0 || dy != 0) && p.scrollBox(n, b.Scrolled[0]+dx, b.Scrolled[1]+dy) {
				if x, y, h, ok = p.stopsOf(host).rect(i, a.up); !ok {
					return
				}
			}
		}
	}
	a.x, a.y, a.h = x, y, h
}

func contains(n, in *dom.Node) bool {
	for ; in != nil && in != n; in = in.Parent {
	}
	return in != nil
}

// AreaCaret is where the caret of the part of the page that is edited is, on
// the page as the window shows it.
func (p *Page) AreaCaret() (x, y, h float64, ok bool) {
	if p == nil || p.area.h <= 0 || p.sel.focus.n == nil {
		return 0, 0, 0, false
	}
	n := p.sel.focus.n
	for n != nil && n.Type != dom.TypeElement {
		n = n.Parent
	}
	if !contains(p.Doc, n) {
		n = p.lastFocused
	}
	return p.area.x, p.area.y + p.boxIndex().ShownAt(n, p.view()), p.area.h, true
}

// pressArea puts the caret in host where the button went down, if there is no
// text to put it in.
func (p *Page) pressArea(host *dom.Node, docX, docY float64) {
	p.area.up, p.area.along, p.area.reveal = false, false, true
	if p.sel.by > 1 && contains(host, p.sel.focus.n) {
		return
	}
	s := p.stopsOf(host)
	y0 := docY - p.boxIndex().ShownAt(host, p.view())
	keys := make([]int, 0, len(s.blank))
	for i := range s.blank {
		keys = append(keys, i)
	}
	slices.Sort(keys)
	for _, i := range keys {
		if _, y, h, ok := s.rect(i, false); ok && y0 >= y-1 && y0 < y+h+1 {
			q := s.at(i)
			p.Select(q.n, q.off, q.n, q.off)
			p.sel.first, p.sel.put = [2]point{q, q}, true
			return
		}
	}
	if contains(host, p.sel.focus.n) {
		return
	}
	i := len(s.text)
	if _, y, _, ok := s.rect(0, false); ok && y0 < y {
		i = 0
	}
	if q := s.at(i); q.n != nil {
		p.Select(q.n, q.off, q.n, q.off)
		p.sel.first, p.sel.put = [2]point{q, q}, true
	}
}

// keyArea gives a key to the script that edits host.
func (p *Page) keyArea(host *dom.Node, ev KeyInputEvent, res *ClickResult) {
	if p.EnsureJS() != nil || p.JSDOM == nil {
		return
	}
	v, err := p.Runtime.Call("__editKey", p.JSDOM.ID(host), ev.Key, ev.Text, ev.Shift, ev.Word, ev.Paste)
	if err == nil && v == true {
		res.Changed = true
		p.sel.stale, p.frameDirty, p.area.reveal = true, true, true
	}
}

// revealCaret scrolls the window to the caret after a key.
func (p *Page) revealCaret(res *ClickResult) {
	p.LayoutBox(p.viewportW, res.Focus)
	_, y, h, ok := p.AreaCaret()
	if !ok || p.viewportH <= 0 {
		return
	}
	to := p.scrollY
	if y < to {
		to = max(0, y-8)
	} else if y+h > to+p.viewportH {
		to = y + h + 8 - p.viewportH
	}
	if to != p.scrollY {
		res.ScrollTo = &to
	}
}

// FieldCommand does a command of document.execCommand in the field n.
func (p *Page) FieldCommand(n *dom.Node, kind, text string) bool {
	if kind == "commit" { // a script takes the focus from it
		p.commitField(n)
		return true
	}
	if !isEditableNode(n) || n.HasAttr("readonly") {
		return false
	}
	ev := KeyInputEvent{Text: text, Paste: true}
	switch kind {
	case "delete":
		ev = KeyInputEvent{Key: "Backspace"}
	case "forwardDelete":
		ev = KeyInputEvent{Key: "Delete"}
	case "insertParagraph", "insertLineBreak":
		if n.Tag != "textarea" {
			return false
		}
		ev = KeyInputEvent{Key: "Enter"}
	case "selectAll":
		p.selectField(n)
		return true
	case "undo", "redo":
		if !p.undo(n, kind == "redo") {
			return false
		}
		p.dispatchInputEvent(n, "input", map[string]string{"undo": "historyUndo", "redo": "historyRedo"}[kind], nil)
		return true
	}
	c, ok := p.changeOf(n, ev)
	if !ok {
		return false
	}
	if c.kind == "insertFromPaste" {
		c.kind = "insertText"
	}
	if kind == "insertParagraph" {
		c.kind = kind
	}
	p.apply(n, c)
	p.dispatchInputEvent(n, "input", c.kind, c.data)
	return true
}

// TextPoint is the place in the text at a point of the window, for scripts.
func (p *Page) TextPoint(x, y float64) (*dom.Node, int) {
	x, y = x+p.scrollX, y+p.scrollY
	n := p.under(x, y)
	if n == nil {
		return nil, 0
	}
	near, _, _, ok := p.textUnder(x, y)
	if !ok || !contains(n, near.n) {
		return n, 0
	}
	return near.n, near.off
}

// Caret is where the caret stands that a window draws when n has the focus:
// a part of the page that is edited, or a frame with one.
type Caret struct {
	X, Y, H float64
	Room    [4]float64 // what it shows in: x, y, width and height
	Ink     color.NRGBA
}

// CaretIn is the caret when n has the focus, on the page as the window shows it.
func (p *Page) CaretIn(n *dom.Node) (c Caret, ok bool) {
	if p == nil || n == nil || p.lastBox == nil {
		return c, false
	}
	if f := p.frames[n]; f != nil && f.page != nil {
		if c, ok = f.page.CaretIn(f.focus); !ok {
			return c, false
		}
		x, y, w, h := p.frameRect(n)
		y += p.boxIndex().ShownAt(n, p.view())
		c.X, c.Y = c.X+x, c.Y+y-f.page.scrollY
		c.Room = [4]float64{x, y, w, h}
		return c, true
	}
	if EditHost(n) != n || n.Tag == "canvas" {
		return c, false
	}
	if c.X, c.Y, c.H, ok = p.AreaCaret(); !ok {
		return c, false
	}
	c.Room = [4]float64{c.X, c.Y, 4, c.H}
	at := p.sel.focus.n
	for at.Type != dom.TypeElement && at.Parent != nil {
		at = at.Parent
	}
	c.Ink = color.NRGBA{A: 255}
	if st := p.Styles[at]; st != nil {
		c.Ink = st.Color
	}
	return c, true
}
