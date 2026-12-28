package content

import (
	"image/color"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// point is a place in the document, as scripts name it: a text and how many
// UTF-16 units of it are before, or an element and how many of its children.
type point struct {
	n   *dom.Node
	off int
}

// selection is what is selected of the page: from anchor, where the user
// began, to focus. Fields keep their own.
type selection struct {
	anchor, focus point
	stale         bool // the boxes don't show it yet
	marked        bool // the boxes show one

	// While the button is down, the selection grows by whole characters,
	// words or blocks, and always has the first of them.
	by    int // 1, 2, 3; 0 if it isn't growing
	first [2]point
	put   bool // the button went down where there is no text

	clicks int // that came one after the other at one place
	at     time.Time
	x, y   float64
}

const (
	clickTime = 500 * time.Millisecond
	clickWay  = 4.0
)

// The colors of what is selected, as in Chromium: white on #3367d1, which lets
// a fifth of what is under it through.
var (
	selectedInk  = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	selectedBack = color.NRGBA{G: 65, B: 198, A: 204}
)

// countClick counts a press at a place: 2 for a double click.
func (s *selection) countClick(x, y float64) int {
	now := time.Now()
	if now.Sub(s.at) > clickTime || math.Abs(x-s.x) > clickWay || math.Abs(y-s.y) > clickWay {
		s.clicks = 0
	}
	s.clicks++
	s.at, s.x, s.y = now, x, y
	return s.clicks
}

// selectable reports whether a press on n begins a selection.
func (p *Page) selectable(n *dom.Node) bool {
	for cur := n; cur != nil; cur = cur.Up() {
		if cur.Type != dom.TypeElement {
			continue
		}
		switch cur.Tag {
		case "input", "textarea", "select", "button", "img", "audio", "video", "iframe":
			return false
		case "a":
			if cur.Get("href") != "" && EditHost(cur) == nil {
				return false
			}
		}
		if cur.Get("draggable") == "true" && EditHost(n) == nil { // text being edited is selected instead
			return false
		}
	}
	return !p.keepsOut(n)
}

// keepsOut reports whether what is in n can't be selected. What is edited always can.
func (p *Page) keepsOut(n *dom.Node) bool {
	for ; n != nil && n.Type != dom.TypeElement; n = n.Parent {
	}
	st := p.Styles[n]
	return st != nil && st.UserSelect == "none" && EditHost(n) == nil
}

// textUnder is the text nearest to a point: the place between two characters,
// and the character. In a box without text that lies over others it is that box.
func (p *Page) textUnder(docX, docY float64) (near, char point, on, ok bool) {
	box := p.LayoutBox(p.viewportW, p.lastFocused)
	s, ok := p.boxIndex().TextAt(box, docX, docY, p.view(), func(n *dom.Node) bool {
		return p.keepsOut(n) || n.Tag == "input" || n.Tag == "textarea" || n.Tag == "select"
	})
	if !ok {
		return near, char, false, false
	}
	near, ok = p.pointAt(s.Node, s.At, s.Next)
	if !ok {
		return near, char, false, false
	}
	if over := p.ElementAt(docX-p.scrollX, docY-p.scrollY); over != nil && p.covers(over, s.Node) {
		return point{over, 0}, point{over, 0}, false, true
	}
	char, ok = p.pointAt(s.Node, s.Char, !s.Blank)
	return near, char, s.On, ok
}

// covers reports whether n is in a box out of the flow that text isn't in.
func (p *Page) covers(n, text *dom.Node) bool {
	for ; n != nil; n = n.Up() {
		if st := p.Styles[n]; st != nil && (st.Position == "absolute" || st.Position == "fixed") {
			break
		}
	}
	if n == nil {
		return false
	}
	for ; text != nil; text = text.Up() {
		if text == n {
			return false
		}
	}
	return true
}

// Selecting reports whether a selection follows the mouse.
func (p *Page) Selecting() bool { return p != nil && p.press.held && p.sel.by > 0 }

// overText reports whether there is text at a point of n that can be selected.
func (p *Page) overText(n *dom.Node, docX, docY float64) bool {
	if n == nil || !p.selectable(n) {
		return false
	}
	_, _, on, ok := p.textUnder(docX, docY)
	return on && ok
}

// startSelect begins a selection where the button went down on target.
func (p *Page) startSelect(target *dom.Node, docX, docY float64, extend bool) (changed bool) {
	if !p.selectable(target) {
		return false
	}
	near, char, on, ok := p.textUnder(docX, docY)
	if !ok {
		return p.unselect()
	}
	if p.Runtime != nil && p.JSDOM != nil {
		from := target
		if on {
			from = near.n
		}
		if v, _ := p.Runtime.Call("__selectStart", p.JSDOM.ID(from)); v == true {
			return false
		}
	}
	s := &p.sel
	if extend && s.anchor.n != nil {
		s.by, s.first = 1, [2]point{s.anchor, s.anchor}
		return p.growSelect(docX, docY)
	}
	s.by = (s.clicks-1)%3 + 1
	switch s.by {
	case 1:
		s.first = [2]point{near, near}
	case 2:
		s.first = wordAt(char)
	case 3:
		s.first = p.blockAt(char)
	}
	return p.Select(s.first[0].n, s.first[0].off, s.first[1].n, s.first[1].off)
}

// growSelect takes the selection to where the mouse is.
func (p *Page) growSelect(docX, docY float64) (changed bool) {
	s := &p.sel
	if s.by == 0 || s.put && math.Abs(docX-s.x) <= clickWay && math.Abs(docY-s.y) <= clickWay {
		return false
	}
	near, char, _, ok := p.textUnder(docX, docY)
	if !ok {
		return false
	}
	to := [2]point{near, near}
	switch s.by {
	case 2:
		to = wordAt(char)
	case 3:
		to = p.blockAt(char)
	}
	from := s.first[0]
	end := to[1]
	if p.comesBefore(to[0], s.first[0]) {
		from, end = s.first[1], to[0]
	} else if p.comesBefore(end, s.first[1]) {
		end = s.first[1]
	}
	return p.Select(from.n, from.off, end.n, end.off)
}

// Select selects what is between two places, and tells scripts. It reports
// whether that is something else than before.
func (p *Page) Select(anchor *dom.Node, a int, focus *dom.Node, f int) bool {
	if !p.SetSelected(anchor, a, focus, f) {
		return false
	}
	if p.Runtime != nil && p.JSDOM != nil {
		_, _ = p.Runtime.Call("__userSelect", p.JSDOM.ID(anchor), a, p.JSDOM.ID(focus), f)
	}
	return true
}

// SetSelected is Select for scripts, which know.
func (p *Page) SetSelected(anchor *dom.Node, a int, focus *dom.Node, f int) bool {
	from, to := point{anchor, a}, point{focus, f}
	if p.sel.anchor == from && p.sel.focus == to {
		return false
	}
	p.sel.anchor, p.sel.focus, p.sel.stale = from, to, true
	p.frameDirty = true
	return true
}

func (p *Page) unselect() bool { return p.Select(nil, 0, nil, 0) }

// SelectAll selects the whole page.
func (p *Page) SelectAll() bool {
	top := p.modal()
	if top == nil {
		top = p.Doc.First("body")
	}
	return top != nil && p.Select(top, 0, top, len(top.Children))
}

// SelectedText is what of the page is selected, as text to copy.
func (p *Page) SelectedText() string {
	if p == nil || p.Doc == nil {
		return ""
	}
	if f := p.frames[p.lastFocused]; f != nil && f.page != nil {
		return f.page.SelectedText()
	}
	if s := p.fieldText(); s != "" {
		return s
	}
	return p.OwnSelectedText()
}

// OwnSelectedText is what is selected of the document itself, not of its fields and frames.
func (p *Page) OwnSelectedText() string {
	from, to, ok := p.selected()
	if !ok {
		return ""
	}
	if p.stylesDirty || p.Styles == nil {
		p.RefreshStyles()
	}
	return p.shownText(from, to, true)
}

// InnerText is the text of n as it is shown.
func (p *Page) InnerText(n *dom.Node) string {
	if p.stylesDirty || p.Styles == nil {
		p.RefreshStyles()
	}
	if !p.displayed(n) {
		return n.TextContent()
	}
	return p.shownText(point{n, 0}, point{n, len(n.Children)}, false)
}

// selected is the selection in the order of the document, if it has anything.
func (p *Page) selected() (from, to point, ok bool) {
	from, to = p.sel.anchor, p.sel.focus
	if from.n == nil || to.n == nil || from == to {
		return from, to, false
	}
	first, both := p.order(from, to)
	if !both {
		return from, to, false
	}
	if first == to {
		from, to = to, from
	}
	return from, to, true
}

func (p *Page) comesBefore(a, b point) bool {
	first, _ := p.order(a, b)
	return a != b && first == a
}

// order returns which of a and b comes first, and whether both are in the
// document.
func (p *Page) order(a, b point) (first point, both bool) {
	found := 0
	at := func(q point) bool {
		if q == a || q == b {
			if found == 0 {
				first = q
			}
			found++
			if a == b {
				found = 2
			}
		}
		return found < 2
	}
	var visit func(n *dom.Node) bool
	visit = func(n *dom.Node) bool {
		if n.Type == dom.TypeText {
			if a.n == n && b.n == n {
				if !at(point{n, min(a.off, b.off)}) {
					return false
				}
				return at(point{n, max(a.off, b.off)})
			}
			if a.n == n {
				return at(a)
			}
			return b.n != n || at(b)
		}
		return eachChild(n, func(i int) bool { return at(point{n, i}) }, visit)
	}
	visit(p.Doc)
	return first, found == 2
}

// eachChild visits what n shows, and says where among its children that is.
// It ends when one of them returns false.
func eachChild(n *dom.Node, at func(i int) bool, visit func(*dom.Node) bool) bool {
	if n.ShadowRoot != nil {
		if !at(0) || !visit(n.ShadowRoot) {
			return false
		}
		for i := range n.Children {
			if !at(i + 1) {
				return false
			}
		}
		return true
	}
	if n.Tag == "slot" {
		if in := n.AssignedNodes(); len(in) > 0 {
			for _, c := range in {
				if !visit(c) {
					return false
				}
			}
			return true
		}
	}
	for i, c := range n.Children {
		if !at(i) || !visit(c) {
			return false
		}
	}
	return at(len(n.Children))
}

// visitor is told of what is between two places.
type visitor struct {
	enter, leave func(n *dom.Node)
	text         func(n *dom.Node, from, to int) // UTF-16 units
}

// document tells v of what is in n in the document itself, without the shadow trees in it.
func (v visitor) document(n *dom.Node) {
	for _, c := range n.Children {
		if n.ShadowRoot != nil && c.AssignedSlot() == nil || n.Tag == "details" && !n.HasAttr("open") && c.Tag != "summary" {
			continue // it isn't shown
		}
		if c.Type == dom.TypeText {
			v.text(c, 0, len16(c.Text))
			continue
		}
		v.enter(c)
		v.document(c)
		v.leave(c)
	}
}

// between goes from one place to a later one.
func (p *Page) between(from, to point, v visitor) {
	in := false
	at := func(q point) bool {
		if q == from {
			in = true
		}
		return q != to
	}
	var visit func(n *dom.Node) bool
	visit = func(n *dom.Node) bool {
		if n.Type == dom.TypeText {
			a, b := 0, len16(n.Text)
			if n == from.n {
				in, a = true, min(from.off, b)
			}
			if n == to.n {
				b = min(to.off, b)
			}
			if in && a <= b {
				v.text(n, a, b)
			}
			return n != to.n
		}
		if in && v.enter != nil {
			v.enter(n)
		}
		if !eachChild(n, func(i int) bool { return at(point{n, i}) }, visit) {
			return false
		}
		if in && v.leave != nil {
			v.leave(n)
		}
		return true
	}
	if from.n == to.n { // the rest of the document isn't between them
		visit(from.n)
		return
	}
	root := from.n.Root()
	if root != to.n.Root() {
		root = p.Doc
	}
	visit(root)
}

func len16(s string) int {
	n := 0
	for _, r := range s {
		n += max(utf16.RuneLen(r), 1)
	}
	return n
}

// cut returns the units from from to to of s.
func cut(s string, from, to int) string {
	at, a, b := 0, len(s), len(s)
	for i, r := range s {
		if at >= from && a == len(s) {
			a = i
		}
		if at >= to {
			b = i
			break
		}
		at += max(utf16.RuneLen(r), 1)
	}
	return s[min(a, b):b]
}

// markSelected puts the selection into the boxes.
func (p *Page) markSelected() {
	p.sel.stale = false
	if p.lastBox == nil {
		return
	}
	defer p.markField()
	defer p.areaCaret()
	sel := map[*dom.Node]layout.Selected{}
	from, to, ok := p.selected()
	if !ok {
		if p.sel.marked {
			p.lastBox.Mark(nil)
			p.sel.marked = false
		}
		return
	}
	places := placer{p: p}
	var last *dom.Node
	p.between(from, to, visitor{
		enter: func(n *dom.Node) {
			switch n.Tag {
			case "img", "input", "textarea", "video", "canvas", "svg":
				if !p.keepsOut(n) {
					s := p.selectedColors(n)
					s.All = true
					sel[n] = s
				}
			}
		},
		text: func(n *dom.Node, a, b int) {
			up := n.Parent
			if up == nil || a == b || p.keepsOut(up) {
				return
			}
			s, ok := sel[up]
			if !ok {
				s = p.selectedColors(up)
				s.From = places.of(n, a)
			}
			s.To = places.of(n, b)
			sel[up] = s
			last = up
		},
	})
	if s, ok := sel[last]; ok {
		s.Last = true
		sel[last] = s
	}
	p.lastBox.Mark(sel)
	p.sel.marked = true
}

// selectedColors are those of ::selection for what is in n.
func (p *Page) selectedColors(n *dom.Node) (s layout.Selected) {
	s.Ink, s.Back = selectedInk, selectedBack
	st := p.Styles[n]
	if st != nil && st.Darkened {
		defer func() {
			s.Ink, s.Back = css.Darken(s.Ink, css.RoleInk, st.Background), css.Darken(s.Back, css.RoleChosen, st.Background)
		}()
	}
	if st == nil || st.Selected == nil {
		return s
	}
	if own := st.Selected; own.Background.A > 0 || own.SetsInk() {
		if s.Ink, s.Back = st.Color, own.Background; own.SetsInk() {
			s.Ink = own.Color
		}
	}
	return s
}

// placer finds places in the text of elements, where layout counts only what
// shows.
type placer struct {
	p     *Page
	start map[*dom.Node]layout.TextPlace // of a text in what its element says
}

func (l *placer) of(n *dom.Node, off int) layout.TextPlace {
	at, ok := l.start[n]
	if !ok {
		if l.start == nil {
			l.start = map[*dom.Node]layout.TextPlace{}
		}
		var sum layout.TextPlace
		for _, c := range n.Parent.Children {
			if c.Type == dom.TypeText {
				l.start[c] = sum
				sum = l.p.along(c, sum, math.MaxInt, nil)
			}
		}
		at = l.start[n]
	}
	return l.p.along(n, at, off, nil)
}

// along goes from the place at at the start of the text n over off UTF-16
// units, or until stop says so.
func (p *Page) along(n *dom.Node, at layout.TextPlace, off int, stop func(at layout.TextPlace, r rune, off int) bool) layout.TextPlace {
	keep, lines := p.keepsSpace(n.Parent)
	unit, joined := 0, false
	for _, r := range n.Text {
		if unit >= off {
			break
		}
		if stop != nil && stop(at, r, unit) {
			return at
		}
		switch {
		case !unicode.IsSpace(r):
			at, joined = layout.TextPlace{Solid: at.Solid + 1}, false
		case r == '\n' && lines: // no character of a line
			joined = false
		case keep || r == '\u00a0' || r == '\u0085':
			at.Space++
			joined = false
		case !joined:
			at.Space++
			joined = true
		}
		unit += max(utf16.RuneLen(r), 1)
	}
	return at
}

// keepsSpace reports whether the white space in n shows as it is, and whether
// its line breaks do.
func (p *Page) keepsSpace(n *dom.Node) (spaces, lines bool) {
	if st := p.Styles[n]; st != nil {
		switch st.WhiteSpace {
		case "pre", "pre-wrap", "break-spaces":
			return true, true
		case "pre-line":
			return false, true
		}
	}
	return false, false
}

// pointAt is the place at of the text of the element n. If ahead is set, that
// is before the next character, and otherwise after the last.
func (p *Page) pointAt(n *dom.Node, at layout.TextPlace, ahead bool) (point, bool) {
	var sum layout.TextPlace
	last, ok := point{}, false
	for _, c := range n.Children {
		if c.Type != dom.TypeText || c.Text == "" {
			continue
		}
		found := -1
		sum = p.along(c, sum, math.MaxInt, func(now layout.TextPlace, r rune, off int) bool {
			if now.Solid < at.Solid || now.Solid == at.Solid && now.Space < at.Space {
				return false
			}
			if unicode.IsSpace(r) && (ahead && at.Space == 0 && (r == '\n' || p.collapses(n, r)) || now == at && at.Space > 0 && r != '\n' && p.collapses(n, r)) {
				return false // on to the next character, or over what collapses
			}
			found = off
			return true
		})
		if found >= 0 {
			return point{c, found}, true
		}
		last, ok = point{c, len16(c.Text)}, true
		if !ahead && sum == at {
			return last, true
		}
	}
	return last, ok
}

// collapses reports whether r is white space that shows as one with what is
// before it.
func (p *Page) collapses(n *dom.Node, r rune) bool {
	keep, _ := p.keepsSpace(n)
	return !keep && r != '\u00a0' && r != '\u0085'
}

// wordAt is the word at a place, or the white space or the sign there.
func wordAt(at point) [2]point {
	if at.n.Type != dom.TypeText {
		return [2]point{at, at}
	}
	text := []rune(at.n.Text)
	unit := make([]int, len(text)+1)
	i := len(text)
	for j, r := range text {
		if unit[j] >= at.off && i == len(text) {
			i = j
		}
		unit[j+1] = unit[j] + max(utf16.RuneLen(r), 1)
	}
	from, to := wordIn(text, i)
	return [2]point{{at.n, unit[from]}, {at.n, unit[to]}}
}

// wordIn is wordAt for the character i of a text.
func wordIn(text []rune, i int) (from, to int) {
	if i >= len(text) {
		i = len(text) - 1
	}
	if i < 0 {
		return 0, 0
	}
	kind := func(j int) int {
		r := text[j]
		switch {
		case unicode.IsSpace(r):
			return 1
		case unicode.In(r, unicode.Han):
			return 3
		case unicode.In(r, unicode.Hiragana):
			return 4
		case unicode.In(r, unicode.Katakana) || r == 'ー':
			return 5
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '_':
			return 2
		case (r == '\'' || r == '’' || r == '.' || r == ',') && j > 0 && j+1 < len(text):
			a, b := text[j-1], text[j+1]
			if unicode.IsDigit(a) && unicode.IsDigit(b) && r != '’' || r != ',' && unicode.IsLetter(a) && unicode.IsLetter(b) {
				return 2
			}
		}
		return 0
	}
	from, to = i, i+1
	if k := kind(i); k != 0 {
		for from > 0 && kind(from-1) == k {
			from--
		}
		for to < len(text) && kind(to) == k {
			to++
		}
	}
	return from, to
}

// blockAt is the whole text of the block that a place is in, up to a <br>.
func (p *Page) blockAt(at point) [2]point {
	block := at.n
	for block.Parent != nil && (block.Type != dom.TypeElement || p.inline(block)) {
		block = block.Parent
	}
	out := [2]point{at, at}
	seen, done := false, false
	var visit func(*dom.Node)
	visit = func(n *dom.Node) {
		for _, c := range n.Children {
			switch {
			case done:
				return
			case c.Type == dom.TypeText:
				if c == at.n {
					seen = true
				}
				if strings.TrimSpace(c.Text) == "" {
					continue
				}
				if out[0].n == nil {
					out[0] = point{c, 0}
				}
				out[1] = point{c, len16(c.Text)}
			case c.Tag == "br" || c.Type == dom.TypeElement && !p.inline(c):
				if seen {
					done = true
					return
				}
				out[0] = point{}
			default:
				visit(c)
			}
		}
	}
	out[0] = point{}
	visit(block)
	if out[0].n == nil {
		return [2]point{at, at}
	}
	return out
}

// inline reports whether n is part of a line. What is in a flex box or a grid
// is not: each is a box by itself.
func (p *Page) inline(n *dom.Node) bool {
	st := p.Styles[n]
	if st != nil && st.Display != "contents" && n.Tag != "br" {
		in := n.Parent
		for in != nil && p.Styles[in] != nil && p.Styles[in].Display == "contents" {
			in = in.Parent
		}
		if in != nil && p.Styles[in] != nil && (strings.HasSuffix(p.Styles[in].Display, "flex") || strings.HasSuffix(p.Styles[in].Display, "grid")) {
			return false
		}
	}
	return st != nil && (strings.HasPrefix(st.Display, "inline") || st.Display == "contents" || strings.HasPrefix(st.Display, "ruby"))
}

// shownText is the text between two places as it looks, with the breaks
// between blocks (HTML, "rendered text collection steps"). picked leaves out
// what can't be selected.
func (p *Page) shownText(from, to point, picked bool) string {
	var out strings.Builder
	breaks := 0    // due before the next text
	tab := false   // due too
	space := false // due too
	begun := false // whether the line has text
	if picked && from.n != nil && from.n.Type == dom.TypeText && from.off > 0 && from.off <= len(from.n.Text) {
		begun = !strings.ContainsRune(" \t\r\n\f", rune(from.n.Text[from.off-1])) // a space after a word is one
	}
	flush := func() {
		if out.Len() > 0 && breaks > 0 {
			out.WriteString(strings.Repeat("\n", breaks))
			begun = false
		} else if tab {
			out.WriteByte('\t')
			begun = false
		}
		if space && begun && breaks == 0 {
			out.WriteByte(' ')
		}
		breaks, tab, space = 0, false, false
	}
	style := func(n *dom.Node) *css.Style { return p.Styles[n] }
	edge := func(n *dom.Node, end bool) {
		st := style(n)
		if n.Type != dom.TypeElement || st == nil || st.Display == "none" || !p.displayed(n) {
			return
		}
		// A selection has a line for what can't be seen, and none for what is out of the flow.
		if !picked && (st.Visibility == "hidden" || st.Visibility == "collapse") {
			return
		}
		if n.Tag != "br" && strings.HasPrefix(st.Display, "inline") && (!picked && outOfFlow(st) || p.item(n)) {
			breaks, tab, space = max(breaks, 1), false, false
			return
		}
		switch d := st.Display; {
		case n.Tag == "br":
			if picked && (n.NS != "" || d == "contents" || !p.displayed(n) || !p.pickable(n)) {
				return
			}
			if !end {
				flush()
				out.WriteByte('\n')
				begun = false
			}
		case d == "table-cell":
			if end && nextCell(n) {
				tab, space = true, false
			}
		case d == "table-row":
			breaks, tab, space = max(breaks, 1), false, false
		case strings.HasPrefix(d, "inline") || d == "contents" || strings.HasPrefix(d, "ruby"):
		case n.Tag == "p":
			breaks, tab, space = 2, false, false
		default:
			breaks, tab, space = max(breaks, 1), false, false
		}
	}
	v := visitor{
		enter: func(n *dom.Node) { edge(n, false) },
		leave: func(n *dom.Node) { edge(n, true) },
		text: func(n *dom.Node, a, b int) {
			st := style(n.Parent)
			if st == nil || !p.displayed(n.Parent) || st.Visibility == "hidden" || st.Visibility == "collapse" {
				return
			}
			if picked && !p.pickable(n.Parent) {
				if space && begun && breaks == 0 && strings.TrimSpace(n.Text) != "" { // it is between two others
					out.WriteByte(' ')
					space = false
				}
				return
			}
			s := cut(n.Text, a, b)
			switch st.TextTransform {
			case "uppercase":
				s = strings.ToUpper(s)
			case "lowercase":
				s = strings.ToLower(s)
			}
			keep, lines := p.keepsSpace(n.Parent)
			for _, r := range s {
				switch {
				case r == '\n' && lines:
					flush()
					out.WriteByte('\n')
					begun = false
				case !keep && (r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f'):
					space = true
				default:
					flush()
					out.WriteRune(r)
					begun = true
				}
			}
		},
	}
	if picked {
		p.between(from, to, v)
	} else {
		v.document(from.n)
	}
	if picked && space && begun && (to.n.Type == dom.TypeText || to.off < len(to.n.Children)) {
		out.WriteByte(' ')
	}
	return out.String()
}

// pickable reports whether what is in n can be selected.
func (p *Page) pickable(n *dom.Node) bool {
	if p.keepsOut(n) {
		return false
	}
	for ; n != nil; n = n.Up() {
		if st := p.Styles[n]; n.Type == dom.TypeElement && (n.HasAttr("inert") || st != nil && st.Contain&css.SeenNever != 0) {
			return false
		}
	}
	return true
}

// nextCell reports whether another cell follows n in its row.
func nextCell(n *dom.Node) bool {
	for s := n.Sibling(1); s != nil; s = s.Sibling(1) {
		if s.Type == dom.TypeElement {
			return true
		}
	}
	return false
}

// displayed reports whether n and what it is in have a display.
func (p *Page) displayed(n *dom.Node) bool {
	for ; n != nil && n.Type == dom.TypeElement; n = n.Up() {
		if st := p.Styles[n]; st == nil || st.Display == "none" {
			return false
		}
	}
	return true
}

// SelectBetween selects the text between two points of the document, such as a
// match of the search in the page. It reports whether that changed anything.
func (p *Page) SelectBetween(x0, y0, x1, y1 float64) bool {
	a, _, _, ok := p.textUnder(x0+0.01, y0)
	b, _, _, ok2 := p.textUnder(x1-0.01, y1)
	return ok && ok2 && p.Select(a.n, a.off, b.n, b.off)
}

// outOfFlow reports whether st takes a box out of the lines around it.
func outOfFlow(st *css.Style) bool {
	return st.Float == "left" || st.Float == "right" || st.Position == "absolute" || st.Position == "fixed"
}

// item reports whether n is in a flexible box or a grid, whose items are blocks.
func (p *Page) item(n *dom.Node) bool {
	for n = n.Up(); n != nil; n = n.Up() {
		st := p.Styles[n]
		if st == nil || st.Display != "contents" {
			return st != nil && (strings.HasSuffix(st.Display, "flex") || strings.HasSuffix(st.Display, "grid"))
		}
	}
	return false
}
