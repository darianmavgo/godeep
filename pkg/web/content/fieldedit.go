package content

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/forms"
	"github.com/darianmavgo/gomium/web/layout"
)

// edit is where the caret of a text field is, and what of its text is
// selected, in characters. The caret is at the end of that, or at its start if
// back is set.
type edit struct {
	from, to int
	back     bool
	text     string  // which the places are in
	across   float64 // where the caret goes up and down, while it does
	along    bool
	slid     float64 // how far the text of an input is
	reveal   bool    // the caret has moved: scroll to it

	past, future []version // for undo
	typing       bool      // what is typed next belongs to the last version
}

type version struct {
	text     string
	from, to int
}

func (e *edit) caret() int {
	if e.back {
		return e.from
	}
	return e.to
}

// put puts the caret at a place. With extend, the selection goes on to there.
func (e *edit) put(at int, extend bool) {
	fixed := at
	if extend {
		if fixed = e.from; e.back {
			fixed = e.to
		}
	}
	e.from, e.to, e.back, e.reveal, e.typing = min(at, fixed), max(at, fixed), at < fixed, true, false
}

// editing is the edit of the field n.
func (p *Page) editing(n *dom.Node) *edit {
	e := p.edits.get(n)
	if e == nil {
		e = &edit{text: nodeValue(n)}
		p.edits.put(n, e)
	}
	if v := nodeValue(n); v != e.text { // a script has set it
		same := n.Tag == "textarea" && !n.Holds("value")
		if at := utf8.RuneCountInString(v); !same {
			e.put(at, false)
		} else if oneBreak.Replace(v) != oneBreak.Replace(e.text) { // the markup has changed
			e.put(0, false)
		}
		e.text = v
		e.reveal = false
		e.past, e.future = nil, nil
	}
	return e
}

var oneBreak = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// showing is the text of a field as its lines show it.
func showing(n *dom.Node) string {
	v := nodeValue(n)
	if n.Tag == "input" && inputType(n) == "password" {
		return strings.Repeat("•", utf8.RuneCountInString(v))
	}
	return v
}

// hasCaret reports whether text is typed into n as it is, unlike a date.
func hasCaret(n *dom.Node) bool { return isEditableNode(n) && !layout.IsDate(n) }

// linesOf is the text of the field n on its lines, or nil.
func (p *Page) linesOf(n *dom.Node) *layout.EditText {
	b := p.boxIndex().Box(n)
	if b == nil {
		return nil
	}
	return b.EditText(showing(n))
}

// markField shows the caret and the selection of the field with the focus.
func (p *Page) markField() {
	n := p.lastFocused
	if n == nil {
		n = p.FocusedByScript()
	}
	if n == nil || !hasCaret(n) {
		return
	}
	b, t := p.boxIndex().Box(n), p.linesOf(n)
	if t == nil {
		return
	}
	e := p.editing(n)
	if end, _, _ := t.Caret(t.Len()); n.Tag == "input" && p.Styles[n] != nil && !p.Styles[n].RTL {
		_, x1 := t.Bounds()
		e.slid = max(0, min(e.slid, end+t.Slid()-x1+1)) // no more than is needed for the end
	}
	t.Slide(e.slid)
	x, y, h := t.Caret(e.caret())
	if e.reveal {
		e.reveal = false
		if n.Tag == "input" {
			x0, x1 := t.Bounds()
			end, _, _ := t.Caret(t.Len())
			slid := e.slid
			if x > x1-1 {
				slid += x - x1 + 1
			} else if x < x0 {
				slid += x - x0
			}
			if s := p.Styles[n]; s != nil && !s.RTL { // no more room than is needed at the end
				slid = max(0, min(slid, e.slid+end-x1+1))
			}
			e.slid = slid
			t.Slide(slid)
		} else {
			top, bottom := b.Y+b.BorderW[0], b.Y+b.H-b.BorderW[2]
			left, right := b.X+b.BorderW[3], b.X+b.W-b.BorderW[1]
			dx, dy := min(0, x-left-b.Pad[3])+max(0, x-right+b.Pad[1]+1), min(0, y-top)+max(0, y+h-bottom)
			if dx != 0 || dy != 0 {
				p.scrollBox(n, b.Scrolled[0]+dx, b.Scrolled[1]+dy)
				t = p.linesOf(n)
			}
		}
		x, y, h = t.Caret(e.caret())
	}
	if e.from != e.to {
		h = -1 // a selection has no caret
	}
	b.CaretX, b.CaretY, b.CaretH = x, y, h
	c := p.selectedColors(n)
	t.Mark(e.from, e.to, c.Ink, c.Back)
}

// changedField has the caret and the selection of n painted again.
func (p *Page) changedField() { p.sel.stale, p.frameDirty = true, true }

// movedField is changedField after the person has changed n, or moved the caret in it:
// scripts hear of that, unless the caret is where it was.
func (p *Page) movedField(n *dom.Node, was *edit) {
	p.changedField()
	if e := p.editing(n); was != nil && e.from == was.from && e.to == was.to && e.back == was.back {
		return
	}
	if p.Runtime != nil && p.JSDOM != nil {
		_, _ = p.Runtime.Call("__fieldMoved", p.JSDOM.ID(n))
	}
}

// pressField puts the caret where the button went down on the field n, or
// selects a word, or everything.
func (p *Page) pressField(n *dom.Node, docX, docY float64, extend bool) {
	if !hasCaret(n) {
		return
	}
	p.unselect()
	p.LayoutBox(p.viewportW, n)
	e, t := p.editing(n), p.linesOf(n)
	if t == nil {
		return
	}
	e.along = false
	was := *e
	near, char := t.At(docX, docY-p.boxIndex().ShownAt(n, p.view()))
	p.press.field = n
	s := &p.sel
	s.by = (s.clicks-1)%3 + 1
	if extend {
		s.by = 1
		p.press.from, p.press.to = e.from, e.from
		if e.back {
			p.press.from, p.press.to = e.to, e.to
		}
		e.put(near, true)
	} else {
		p.press.from, p.press.to = p.fieldUnit(n, t, near, char)
		e.from, e.to, e.back, e.reveal = p.press.from, p.press.to, false, true
	}
	p.movedField(n, &was)
}

// fieldUnit is what one step of a selection takes in at a place.
func (p *Page) fieldUnit(n *dom.Node, t *layout.EditText, near, char int) (from, to int) {
	switch p.sel.by {
	case 2:
		if n.Tag == "input" && inputType(n) == "password" {
			return 0, t.Len()
		}
		return wordIn([]rune(nodeValue(n)), char)
	case 3:
		text := []rune(nodeValue(n))
		for from = char; from > 0 && text[from-1] != '\n'; from-- {
		}
		for to = char; to < len(text) && text[to] != '\n'; to++ {
		}
		return from, to
	}
	return near, near
}

// dragField takes the selection of the field that was pressed to where the
// mouse is.
func (p *Page) dragField(docX, docY float64) bool {
	n := p.press.field
	t := p.linesOf(n)
	if t == nil {
		return false
	}
	e := p.editing(n)
	was := *e
	near, char := t.At(docX, docY-p.boxIndex().ShownAt(n, p.view()))
	from, to := p.fieldUnit(n, t, near, char)
	e.from, e.to, e.back = min(from, p.press.from), max(to, p.press.to), from < p.press.from
	if e.from == was.from && e.to == was.to && e.back == was.back {
		return false
	}
	e.reveal = true
	p.movedField(n, &was)
	return true
}

// moveKeys are the keys that only move the caret.
var moveKeys = []string{"ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown", "Home", "End", "PageUp", "PageDown"}

// keyMove moves the caret of n, and reports whether it did.
func (p *Page) keyMove(n *dom.Node, ev KeyInputEvent) bool {
	if !slices.Contains(moveKeys, ev.Key) {
		return false
	}
	p.LayoutBox(p.viewportW, n)
	e, t := p.editing(n), p.linesOf(n)
	if t == nil {
		return false
	}
	text := []rune(nodeValue(n))
	at := e.caret()
	st := p.Styles[n]
	key := ev.Key
	if st != nil && st.RTL { // the keys go by how it looks
		switch key {
		case "ArrowLeft":
			key = "ArrowRight"
		case "ArrowRight":
			key = "ArrowLeft"
		}
	}
	updown := 0
	switch key {
	case "ArrowLeft":
		switch {
		case ev.Word:
			at = wordBefore(text, at)
		case e.from != e.to && !ev.Shift:
			at = e.from
		default:
			at = charBefore(text, at)
		}
	case "ArrowRight":
		switch {
		case ev.Word:
			at = wordAfter(text, at)
		case e.from != e.to && !ev.Shift:
			at = e.to
		default:
			at = charAfter(text, at)
		}
	case "Home":
		if at = t.LineStart(at); ev.Word {
			at = 0
		}
	case "End":
		if at = t.LineEnd(at); ev.Word {
			at = len(text)
		}
	case "ArrowUp":
		updown = -1
	case "ArrowDown":
		updown = 1
	case "PageUp", "PageDown":
		b := p.boxIndex().Box(n)
		_, _, h := t.Caret(at)
		if updown = max(1, int(b.ContentH/max(h, 1))-1); key == "PageUp" {
			updown = -updown
		}
	}
	if updown != 0 {
		if n.Tag == "input" {
			if key == "PageUp" || key == "PageDown" {
				return false
			}
			if at = 0; updown > 0 {
				at = len(text)
			}
		} else {
			if !e.along {
				e.across, _, _ = t.Caret(at)
			}
			at = t.Above(at, updown, e.across)
		}
	}
	e.along = updown != 0
	was := *e
	e.put(at, ev.Shift)
	p.movedField(n, &was)
	return true
}

func joins(r rune) bool {
	return unicode.IsMark(r) || r == '\u200d' || r == '\ufe0f' || r >= 0x1f3fb && r <= 0x1f3ff
}

func charBefore(text []rune, at int) int {
	if at > 0 {
		at--
	}
	for at > 0 && (joins(text[at]) || text[at-1] == '\u200d') {
		at--
	}
	return at
}

func charAfter(text []rune, at int) int {
	if at < len(text) {
		at++
	}
	for at < len(text) && (joins(text[at]) || text[at-1] == '\u200d') {
		at++
	}
	return at
}

func wordBefore(text []rune, at int) int {
	for at > 0 && unicode.IsSpace(text[at-1]) {
		at--
	}
	if at > 0 {
		at, _ = wordIn(text, at-1)
	}
	return at
}

// wordAfter is the start of the next word, as on Windows and Linux.
func wordAfter(text []rune, at int) int {
	if at < len(text) && !unicode.IsSpace(text[at]) {
		_, at = wordIn(text, at)
	}
	for at < len(text) && unicode.IsSpace(text[at]) {
		at++
	}
	return at
}

// change is what a key does to the text of a field.
type change struct {
	from, to int // what goes
	text     string
	kind     string // InputEvent.inputType
	data     *string
}

// changeOf returns what ev does to the text of n. ok is false for nothing.
func (p *Page) changeOf(n *dom.Node, ev KeyInputEvent) (c change, ok bool) {
	if n.HasAttr("readonly") {
		return c, false
	}
	e := p.editing(n)
	text := []rune(e.text)
	c.from, c.to = min(e.from, len(text)), min(e.to, len(text))
	some := c.from != c.to
	switch ev.Key {
	case "Backspace":
		if c.kind = "deleteContentBackward"; !some && ev.Word {
			c.from, c.kind = wordBefore(text, c.to), "deleteWordBackward"
		} else if !some {
			c.from = charBefore(text, c.to)
		}
		return c, c.from != c.to
	case "Delete":
		if c.kind = "deleteContentForward"; !some && ev.Word {
			c.to, c.kind = wordAfter(text, c.from), "deleteWordForward"
		} else if !some {
			c.to = charAfter(text, c.from)
		}
		return c, c.from != c.to
	case "Cut":
		c.kind = "deleteByCut"
		return c, some
	case "Enter":
		c.text, c.kind = "\n", "insertLineBreak"
	default:
		if ev.Text == "" {
			return c, false
		}
		t := ev.Text
		if n.Tag == "input" && inputType(n) == "number" {
			if t = forms.Typeable(t); t == "" && !some {
				return c, false
			}
		}
		if n.Tag == "input" {
			t = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(t)
		} else {
			t = strings.ReplaceAll(strings.ReplaceAll(t, "\r\n", "\n"), "\r", "\n")
		}
		if c.kind = "insertText"; ev.Paste {
			c.kind = "insertFromPaste"
		}
		c.text, c.data = t, &t
	}
	if c.fit(n, e.text) {
		return c, c.text != "" || some
	}
	return c, true
}

// fit shortens what c puts in the text of n to what its maxlength leaves room for,
// and reports whether it had to.
func (c *change) fit(n *dom.Node, now string) bool {
	most := attrNumber(n, "maxlength")
	if most < 0 || inputType(n) == "number" {
		return false
	}
	room := max(0, most-len16(now)+len16(string([]rune(now)[c.from:c.to])))
	if len16(c.text) <= room {
		return false
	}
	short := ""
	for _, r := range c.text { // no half of a character
		if room -= utf16.RuneLen(r); room < 0 {
			break
		}
		short += string(r)
	}
	if c.text = short; c.data != nil {
		c.data = &short
	}
	return true
}

func attrNumber(n *dom.Node, key string) int {
	v, any := 0, false
	for _, r := range strings.TrimSpace(n.Get(key)) {
		if r < '0' || r > '9' || v > 1<<24 {
			return -1
		}
		v, any = v*10+int(r-'0'), true
	}
	if !any {
		return -1
	}
	return v
}

// apply makes the change c to the text of n.
func (p *Page) apply(n *dom.Node, c change) {
	e := p.editing(n)
	text := []rune(e.text)
	from, to := min(c.from, len(text)), min(c.to, len(text))
	typed := c.kind == "insertText" && from == to
	if !typed || !e.typing {
		e.past = append(e.past, version{e.text, e.from, e.to})
		if len(e.past) > 200 {
			e.past = e.past[1:]
		}
	}
	e.future = nil
	p.setField(n, string(text[:from])+c.text+string(text[to:]))
	e.put(from+utf8.RuneCountInString(c.text), false)
	e.typing = typed
	p.movedField(n, nil)
}

func (p *Page) setField(n *dom.Node, text string) {
	e := p.editing(n)
	if p.entered.n != n || p.entered.same {
		p.entered.n, p.entered.text = n, nodeValue(n)
	}
	setNodeValue(n, text)
	p.entered.same = nodeValue(n) == p.entered.text
	n.State |= dom.Typed
	p.closeBubble()
	e.text, e.along = nodeValue(n), false
	p.Changed()
	p.changedField()
}

// undo takes the text of n back to the version before, or forth again.
func (p *Page) undo(n *dom.Node, again bool) bool {
	e := p.editing(n)
	from, to := &e.past, &e.future
	if again {
		from, to = to, from
	}
	if len(*from) == 0 {
		return false
	}
	v := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	*to = append(*to, version{e.text, e.from, e.to})
	p.setField(n, v.text)
	e.from, e.to, e.back, e.reveal, e.typing = v.from, v.to, false, true, false
	p.movedField(n, nil)
	return true
}

// selectField selects all of the text of n.
func (p *Page) selectField(n *dom.Node) {
	e := p.editing(n)
	was := *e
	e.from, e.to, e.back = 0, utf8.RuneCountInString(e.text), false
	p.movedField(n, &was)
}

// FieldSelection is what of the text of the field n is selected, in UTF-16
// units.
func (p *Page) FieldSelection(n *dom.Node) (from, to int, back bool) {
	e := p.editing(n)
	text := []rune(e.text)
	return len16(string(text[:min(e.from, len(text))])), len16(string(text[:min(e.to, len(text))])), e.back
}

// SetFieldSelection selects a part of the text of the field n for a script.
func (p *Page) SetFieldSelection(n *dom.Node, from, to int, back bool) {
	e := p.editing(n)
	was := *e
	e.from = utf8.RuneCountInString(cut(e.text, 0, from))
	e.to = max(e.from, utf8.RuneCountInString(cut(e.text, 0, to)))
	e.back, e.typing = back && e.from != e.to, false
	if e.from != was.from || e.to != was.to || e.back != was.back { // which doesn't scroll to it
		p.changedField()
	}
}

// fieldText is the selected text of the field with the focus.
func (p *Page) fieldText() string {
	n := p.lastFocused
	if n == nil || !hasCaret(n) || inputType(n) == "password" && n.Tag == "input" {
		return ""
	}
	e := p.editing(n)
	text := []rune(e.text)
	return string(text[min(e.from, len(text)):min(e.to, len(text))])
}
