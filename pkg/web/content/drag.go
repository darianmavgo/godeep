package content

import (
	"encoding/json"
	"math"
	"path"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
)

// Dragging and dropping (HTML §6.11), ported from Chromium 162: what the mouse takes along
// (core/page/drag_controller.cc, core/input/mouse_event_manager.cc), and the page that it
// is over (event_handler.cc, core/frame/web_frame_widget_impl.cc). What is dragged stays
// within the tab. The window draws no picture of it yet, nor where text would go.

// What may be done with what is dragged, and what a page would do: DragData.Mask.
const (
	DragCopy  = 1
	DragLink  = 2
	DragMoves = 16
	DragEvery = -1
)

// dragWay is how far the mouse goes with its button down before that is a drag.
const dragWay = 4

// DragItem is what is dragged, in one of its forms.
type DragItem struct {
	Type  string  `json:"type"`
	Data  string  `json:"text"`
	Title *string `json:"title,omitempty"` // of an address
	Base  string  `json:"base,omitempty"`  // of markup
	File  string  `json:"file,omitempty"`  // the name, if it is a file, which has no contents so far
	Bare  string  `json:"bare,omitempty"`  // the markup of a page's own selection, without its looks
}

// DragData is all that is dragged.
type DragData struct {
	Items   []DragItem
	Files   []string // their paths
	Mask    int
	Allowed string // DataTransfer.effectAllowed of its source, "" for what comes from elsewhere
}

// dragSource is what the mouse has taken along. The outermost page has it.
type dragSource struct {
	page   *Page
	on     *dom.Node
	in     *dom.Node // the field or the element whose text it is, if that is edited
	dx, dy float64   // from a point in page to one in the outermost
	data   DragData
	taken  bool // by DragTaker
}

// dragOver is what is dragged over the outermost page.
type dragOver struct {
	data    DragData
	mask    int
	op      int  // what the page would do with it
	handled bool // a script or a field takes it
	fell    bool // it was let go
	buttons int
}

// dragState is what a page knows of drags.
type dragState struct {
	DragTaker    func(d DragData) bool // is told of a drag that begins, and whether it does the rest: DragEnter and so on
	dragging     *dragSource           // the outermost page has these three
	dragOver     *dragOver
	dragLast     [2]float64 // where the mouse was last
	dragAt       *dom.Node  // what a drag is over
	dragOnly     bool       // and it hears of no "drag" before the next "dragover"
	dragX, dragY float64    // from a point in p to one in the outermost page
}

// draggable is what the mouse takes along from a place that it went down on, and what kind
// of thing that is: "selection", "image", "link" or "element".
func (p *Page) draggable(docX, docY float64) (*dom.Node, string) {
	n := p.HitTest(docX, docY)
	if n == nil {
		return nil, ""
	}
	if p.onSelected(docX, docY) {
		if field := p.under(docX, docY); isEditableNode(field) {
			return field, "selection"
		}
		if _, char, on, ok := p.textUnder(docX, docY); on && ok {
			return char.n, "selection"
		}
		return n, "selection"
	}
	if near, _, on, ok := p.textUnder(docX, docY); on && ok && contains(n, near.n) {
		n = near.n
	}
	for cur := n; cur != nil; cur = cur.Up() {
		if cur.Type == dom.TypeText {
			if EditHost(cur) != nil || !underDraggable(cur) && !p.keepsOut(cur) {
				return nil, "" // its text is selected instead
			}
			continue
		}
		if cur.Type != dom.TypeElement {
			continue
		}
		if isEditableNode(cur) || cur.Tag == "select" || isRange(cur) {
			return nil, ""
		}
		switch strings.ToLower(cur.Get("draggable")) {
		case "true":
			if cur.Tag == "img" {
				return cur, "image"
			}
			return cur, "element"
		case "false":
			continue
		}
		if cur.Tag == "img" {
			return cur, "image"
		} else if cur.Tag == "a" && cur.HasAttr("href") {
			return cur, "link"
		}
	}
	return nil, ""
}

// underDraggable reports whether something that n is in can be dragged, as
// HTMLElement.draggable says.
func underDraggable(n *dom.Node) bool {
	for ; n != nil; n = n.Up() {
		if n.Type != dom.TypeElement {
			continue
		}
		v := strings.ToLower(n.Get("draggable"))
		if v == "true" || v != "false" && (n.Tag == "img" || n.Tag == "a" && n.HasAttr("href")) {
			return true
		}
	}
	return false
}

// onSelected reports whether there is selected text at a point.
func (p *Page) onSelected(docX, docY float64) bool {
	if n := p.under(docX, docY); isEditableNode(n) {
		e := p.editing(n)
		if e.from == e.to || n != p.lastFocused {
			return false
		}
		t := p.linesOf(n)
		if t == nil {
			return false
		}
		y := docY - p.boxIndex().ShownAt(n, p.view())
		_, char := t.At(docX, y)
		if char < e.from || char >= e.to {
			return false
		}
		x0, _, _ := t.Caret(char)
		x1, y1, _ := t.Caret(char + 1)
		if x1 < x0 {
			x0, x1 = x1, x0
		}
		_, y0, h := t.Caret(char)
		return y >= y0 && y < y0+h && (y1 != y0 || docX >= x0 && docX < x1)
	}
	from, to, ok := p.selected()
	if !ok {
		return false
	}
	_, char, on, ok := p.textUnder(docX, docY)
	return ok && on && !p.comesBefore(char, from) && p.comesBefore(char, to)
}

// tryDrag has the mouse take along what it went down on once it has gone far enough. It
// reports whether the way of the mouse is about that, and not about text to be selected.
func (p *Page) tryDrag(docX, docY float64) bool {
	was := p.press
	if !was.drag {
		return false
	}
	on, kind := p.draggable(was.x, was.y)
	if on == nil {
		p.press.drag = false
		return false
	}
	if math.Abs(docX-was.x) < dragWay && math.Abs(docY-was.y) < dragWay {
		return true
	}
	if p.EnsureJS() != nil || p.JSDOM == nil { // only now, as a click needs no scripts
		p.press.drag = false
		return false
	}
	p.press.drag, p.sel.by, p.press.field = false, 0, nil
	d := &dragSource{page: p, on: on}
	items := p.dragged(d, kind, was.x, was.y)
	b, _ := json.Marshal(items)
	v, err := p.Runtime.Call("__dragStart", p.JSDOM.ID(on), p.dragInit(on, was.x, was.y, 1), string(b))
	p.ConsumeDOMChanged()
	text, _ := v.(string)
	var got struct {
		Go      bool
		Allowed string
		Items   []DragItem
	}
	if err != nil || json.Unmarshal([]byte(text), &got) != nil || !got.Go || !p.press.held {
		return true
	}
	if isEditableNode(on) && on.Tag == "input" && inputType(on) == "password" {
		return true
	}
	if over := p.under(docX, docY); over != nil {
		_, _ = p.Runtime.Call("__interactCancel", p.JSDOM.ID(over))
	}
	d.data = DragData{Items: got.Items, Allowed: got.Allowed, Mask: maskOf(got.Allowed)}
	p.press.dragged = true
	p.outermost().dragging = d
	return true
}

// dragged is what d has in the beginning, by the kind of thing that it is.
func (p *Page) dragged(d *dragSource, kind string, docX, docY float64) []DragItem {
	l := []DragItem{} // never null, for scripts
	markup := func(n *dom.Node) string {
		v, _ := p.Runtime.Call("__dragMarkup", p.JSDOM.ID(n))
		s, _ := v.(string)
		return s
	}
	link, address := (*dom.Node)(nil), ""
	for n := p.under(docX, docY); n != nil && link == nil; n = n.Up() {
		if n.Type == dom.TypeElement && n.Tag == "a" && n.HasAttr("href") {
			link = n
			address, _ = p.Resolve(strings.TrimSpace(n.Get("href")))
		}
	}
	if link != nil && link == d.on && address != "" && kind != "selection" {
		title := strings.Join(strings.Fields(link.TextContent()), " ")
		l = append(l, DragItem{Type: "text/uri-list", Data: address, Title: &title}, DragItem{Type: "text/plain", Data: address},
			DragItem{Type: "text/html", Data: markup(link), Base: address})
	}
	switch kind {
	case "selection":
		text := ""
		if d.in = d.on; isEditableNode(d.on) {
			e := p.editing(d.on)
			text = string([]rune(nodeValue(d.on))[e.from:e.to])
		} else {
			d.in = EditHost(d.on)
			text = p.OwnSelectedText()
			it := DragItem{Type: "text/html", Base: p.URL}
			v, _ := p.Runtime.Call("__dragSelected")
			if s, ok := v.(string); ok {
				var two [2]string
				_ = json.Unmarshal([]byte(s), &two)
				it.Data, it.Bare = two[0], two[1]
			}
			l = append(l, it)
		}
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\u00a0", " ")
		l = append(l, DragItem{Type: "text/plain", Data: strings.ReplaceAll(text, "\n", "\r\n")})
	case "image":
		src, _ := p.Resolve(strings.TrimSpace(d.on.Get("src")))
		at := src
		if address != "" {
			at = address
		}
		title := d.on.Get("alt")
		if title == "" {
			title = d.on.Get("title")
		}
		name := path.Base(strings.SplitN(strings.SplitN(src, "?", 2)[0], "#", 2)[0])
		return []DragItem{{Type: "text/uri-list", Data: at, Title: &title}, {Type: "text/html", Data: markup(d.on)}, {Type: kindOfFile(name), File: name}}
	}
	return l
}

func maskOf(allowed string) int {
	switch allowed {
	case "none":
		return 0
	case "copy":
		return DragCopy
	case "link":
		return DragLink
	case "move":
		return DragMoves
	case "copyLink":
		return DragCopy | DragLink
	case "copyMove":
		return DragCopy | DragMoves
	case "linkMove":
		return DragLink | DragMoves
	}
	return DragEvery
}

// allowed is what mask says, in the words of DataTransfer.effectAllowed.
func allowed(mask int) string {
	if mask&(DragCopy|DragLink|DragMoves) == DragCopy|DragLink|DragMoves {
		return "all"
	}
	for _, s := range []string{"copyMove", "linkMove", "copyLink", "move", "copy", "link"} {
		if m := maskOf(s); mask&m == m {
			return s
		}
	}
	return "none"
}

func effect(op int) string { return allowed(op) }

func (o *dragOver) allowed() string {
	if a := o.data.Allowed; a != "" && (o.fell || a != "uninitialized") {
		return a
	}
	return allowed(o.mask)
}

// arrives is d as another page gets it, in the order that the browser has it in.
func (d DragData) arrives() DragData {
	l := []DragItem{}
	kinds := []string{"text/plain", "text/uri-list", "text/html"}
	for _, kind := range kinds {
		for _, it := range d.Items {
			if it.Type == kind && it.File == "" && it.Data != "" {
				l = append(l, it)
			}
		}
	}
	for _, f := range d.Files {
		name := path.Base(strings.ReplaceAll(f, `\`, "/"))
		l = append(l, DragItem{Type: kindOfFile(name), File: name})
	}
	for _, it := range d.Items {
		if it.File != "" || it.Type != kinds[0] && it.Type != kinds[1] && it.Type != kinds[2] {
			l = append(l, it)
		}
	}
	d.Items = l
	return d
}

func (p *Page) dragInit(on *dom.Node, docX, docY float64, buttons int) string {
	m := p.mouseInit(on, docX, docY, buttons, 0, 0)
	for _, k := range []string{"pointerId", "pointerType", "isPrimary", "pressure", "width", "height"} {
		delete(m, k)
	}
	m["movementX"], m["movementY"] = 0, 0
	b, _ := json.Marshal(m)
	return string(b)
}

// tellSource tells what is dragged of its way: "drag", or "dragend" with what became of it.
func (p *Page) tellSource(typ string, docX, docY float64, buttons, op int) {
	d := p.dragging
	if d == nil || d.page.Runtime == nil || d.page.JSDOM == nil {
		return
	}
	d.page.Held = p.Held
	_, _ = d.page.Runtime.Call("__dragSource", d.page.JSDOM.ID(d.on), typ, d.page.dragInit(nil, docX-d.dx, docY-d.dy, buttons), effect(op))
	if d.page != p {
		d.page.Changed()
		p.frameDirty = true
	}
}

// tellTarget sends an event of dragging to n, and reports whether a script has taken it and
// the effect that it has chosen.
func (p *Page) tellTarget(typ string, n, other *dom.Node, o *dragOver, docX, docY float64) (took bool, op int) {
	if p.EnsureJS() != nil || p.JSDOM == nil || n == nil || !p.inDocument(n) {
		return false, 0
	}
	id := 0
	if other != nil && p.inDocument(other) {
		id = p.JSDOM.ID(other)
	}
	b, _ := json.Marshal(o.data.Items)
	drop := ""
	if typ == "drop" {
		drop = effect(o.op)
	}
	v, _ := p.Runtime.Call("__dragTarget", p.JSDOM.ID(n), id, typ, p.dragInit(n, docX, docY, o.buttons), string(b), o.allowed(), drop)
	s, _ := v.(string)
	return s != "", maskOf(s) & (DragCopy | DragLink | DragMoves)
}

// dragTo has the page and its frames hear that o is at a point now.
func (p *Page) dragTo(o *dragOver, docX, docY float64) (took bool, op int) {
	if p.LayoutBox(p.viewportW, p.lastFocused) == nil {
		return false, 0
	}
	top := p.outermost()
	drag := func() {
		if d := top.dragging; d != nil {
			top.tellSource("drag", docX+p.dragX, docY+p.dragY, o.buttons, 0)
		}
	}
	n, was := p.under(docX, docY), p.dragAt
	in, f, x, y := p.frameAt(docX, docY)
	if f != nil {
		n = in
		f.page.dragX, f.page.dragY, f.page.Held = p.dragX+docX-x, p.dragY+docY-y, p.Held
	}
	switch {
	case f != nil:
		took, op = f.page.dragTo(o, x, y)
	case n != nil && n != was:
		drag()
		took, op = p.tellTarget("dragenter", n, was, o, docX, docY)
	case n != nil:
		if !p.dragOnly {
			drag()
		}
		took, op = p.tellTarget("dragover", n, nil, o, docX, docY)
		p.dragOnly = false
	}
	if n != was {
		if w := p.frames[was]; w != nil && w.page != nil {
			q := w.page
			q.dragGone(o, docX+p.dragX-q.dragX, docY+p.dragY-q.dragY)
		} else if was != nil {
			p.tellTarget("dragleave", was, n, o, docX, docY)
		}
		p.dragOnly = n != nil
	}
	p.dragAt = n
	return took, op
}

// dragGone has the element that o was over hear that it is over another page.
func (p *Page) dragGone(o *dragOver, docX, docY float64) {
	if f := p.frames[p.dragAt]; f != nil && f.page != nil {
		f.page.dragGone(o, docX+p.dragX-f.page.dragX, docY+p.dragY-f.page.dragY)
	} else if p.dragAt != nil {
		p.tellTarget("dragleave", p.dragAt, nil, o, docX, docY)
	}
	p.dragAt, p.dragOnly = nil, false
}

// pageAt is the innermost page at a point, and the point there.
func (p *Page) pageAt(docX, docY float64) (*Page, float64, float64) {
	if _, f, x, y := p.frameAt(docX, docY); f != nil {
		return f.page.pageAt(x, y)
	}
	return p, docX, docY
}

// DragEnter brings d over the page.
func (p *Page) DragEnter(d DragData, docX, docY float64, buttons int) {
	p.dragOver = &dragOver{data: d.arrives(), mask: d.Mask}
	p.DragMove(d.Mask, docX, docY, buttons)
}

// DragMove moves it to a point, and says what the page would do with it there: DragCopy,
// DragLink, DragMoves or 0.
func (p *Page) DragMove(mask int, docX, docY float64, buttons int) int {
	o := p.dragOver
	if o == nil {
		return 0
	}
	o.mask, o.op, o.handled, o.buttons = mask, 0, false, buttons
	p.dragX, p.dragY = 0, 0
	if p.LayoutBox(p.viewportW, p.lastFocused) == nil {
		return 0
	}
	q, x, y := p.pageAt(docX, docY)
	if d := p.dragging; d != nil && d.page != q && d.page.initiator() != q.initiator() {
		return 0 // no other site's
	}
	if took, op := p.dragTo(o, docX, docY); took {
		if o.handled, o.op = true, op; op&mask == 0 {
			o.op, o.handled = 0, false
		}
	} else if q.dropsInto(o, x, y) != nil {
		if o.handled, o.op = true, DragCopy; q.movesText(x, y) {
			o.op = DragMoves
		}
		if o.op&mask == 0 {
			o.op, o.handled = 0, false
		}
	}
	p.dragChanged()
	return o.op
}

func (p *Page) dragChanged() {
	if p.ConsumeDOMChanged() {
		p.Changed()
	}
	p.frameDirty = true
}

// DragLeave takes what is dragged away from the page.
func (p *Page) DragLeave(docX, docY float64) {
	o := p.dragOver
	if o == nil {
		return
	}
	if p.dragAt != nil {
		q := p
		for f := p.frames[q.dragAt]; f != nil && f.page != nil; f = q.frames[q.dragAt] {
			q = f.page
		}
		if q.dragAt != nil {
			p.tellSource("drag", docX, docY, o.buttons, 0)
		}
		p.dragGone(o, docX, docY)
	}
	p.dragOver = nil
	p.dragChanged()
}

// Drop lets d fall where DragMove has brought it.
func (p *Page) Drop(d DragData, docX, docY float64, buttons int, currentFocus *dom.Node) (res ClickResult) {
	o := p.dragOver
	if o == nil {
		return res
	}
	mask := o.mask
	*o = dragOver{data: d.arrives(), mask: mask, op: o.op, handled: o.handled, fell: true, buttons: buttons}
	if o.op == 0 {
		o.buttons = 0
		p.DragLeave(docX, docY)
		return res
	}
	defer func() { p.dragOver = nil; p.dragChanged() }()
	took := false
	if o.handled {
		q, x, y := p, docX, docY
		for f := q.frames[q.dragAt]; f != nil && f.page != nil; f = q.frames[q.dragAt] {
			q.dragAt, q.dragOnly = nil, false
			x, y = x+q.dragX-f.page.dragX, y+q.dragY-f.page.dragY
			q = f.page
		}
		took, _ = q.tellTarget("drop", q.dragAt, nil, o, x, y)
		q.dragAt, q.dragOnly = nil, false
	}
	res.Handled, res.Changed = true, true
	if !took {
		p.dropText(o, docX, docY, currentFocus, &res)
	}
	p.consumePending(&res)
	return res
}

// DragEnd ends the drag that the mouse has begun on the page, with what became of it.
func (p *Page) DragEnd(docX, docY float64, op int) {
	if p.dragging == nil {
		return
	}
	p.tellSource("dragend", docX, docY, 0, op)
	p.dragging, p.dragOver = nil, nil
	p.dragChanged()
}

// Dragging reports whether the mouse has taken something along.
func (p *Page) Dragging() bool { return p != nil && p.dragging != nil }

// DragCancel ends what DragEnter has begun, whatever it was over: that hears nothing.
func (p *Page) DragCancel(docX, docY float64) {
	p.DragEnd(docX, docY, 0)
	p.dragOver = nil
}

// CancelDrag gives a drag up, as the key Escape does. The button is still down.
func (p *Page) CancelDrag() {
	if d := p.dragging; d != nil && !d.taken {
		x, y := p.dragLast[0], p.dragLast[1]
		p.DragLeave(x, y)
		p.DragEnd(x, y, 0)
	}
}

// dragBegun is for the outermost page: a drag has begun with this move of the mouse.
func (p *Page) dragBegun(docX, docY float64) {
	d := p.dragging
	for q := p; q != d.page && q.press.frame != nil && q.press.frame.page != nil; q = q.press.frame.page {
		d.dx, d.dy = d.dx+q.press.dx, d.dy+q.press.dy
	}
	if d.taken = p.DragTaker != nil && p.DragTaker(d.data); d.taken {
		return
	}
	p.dragLast = [2]float64{docX, docY}
	p.DragEnter(d.data, docX, docY, 1)
	p.DragMove(d.data.Mask, docX, docY, 1)
}

// dragAlong and letDragGo are the move and the release of the mouse while it drags.
func (p *Page) dragAlong(docX, docY float64) bool {
	if d := p.dragging; !d.taken && p.dragLast != [2]float64{docX, docY} {
		p.dragLast = [2]float64{docX, docY}
		p.DragMove(d.data.Mask, docX, docY, 1)
		return true
	}
	return false
}

func (p *Page) letDragGo(currentFocus *dom.Node) (res ClickResult) {
	d := p.dragging
	if d.taken {
		return res
	}
	for q := p; q != nil; {
		was := q.press
		q.press = press{}
		q.setActive(nil)
		if q = nil; was.frame != nil {
			q = was.frame.page
		}
	}
	x, y := p.dragLast[0], p.dragLast[1]
	op := 0
	if p.dragOver != nil {
		op = p.dragOver.op
	}
	res = p.Drop(d.data, x, y, 1, currentFocus)
	p.DragEnd(x, y, op)
	res.Handled, res.Changed = true, true
	return res
}

// dropsInto is what takes o by itself at a point of p: a field, an element that is edited
// or, for files, what they are chosen with.
func (p *Page) dropsInto(o *dragOver, docX, docY float64) *dom.Node {
	n := p.under(docX, docY)
	if len(o.data.Items) == 0 || n == nil {
		return nil
	}
	if n.Tag == "input" && inputType(n) == "file" {
		if k := len(o.data.Files); css.Disabled(n) || k == 0 || k > 1 && !n.HasAttr("multiple") {
			return nil
		}
		return n
	}
	host := EditHost(n)
	if isEditableNode(n) && hasCaret(n) && !n.HasAttr("readonly") && !css.Disabled(n) {
		host = n
	}
	if host == nil {
		return nil
	}
	if d := p.outermost().dragging; d != nil && d.page == p && d.in != nil && p.onSelected(docX, docY) {
		return nil // onto itself
	}
	return host
}

// movesText reports whether the text that is dragged goes from where it was.
func (p *Page) movesText(docX, docY float64) bool {
	d := p.outermost().dragging
	return d != nil && d.page == p && d.in != nil && !p.Held.Ctrl
}

// dropText puts what fell in what is edited there.
func (p *Page) dropText(o *dragOver, docX, docY float64, currentFocus *dom.Node, res *ClickResult) {
	if in, f, x, y := p.frameAt(docX, docY); f != nil {
		*res = p.inFrame(press{frame: f, in: in}, currentFocus, func() (r ClickResult) {
			f.page.Held = p.Held
			f.page.dropText(o, x, y, f.focus, &r)
			return r
		})
		return
	}
	n := p.dropsInto(o, docX, docY)
	if n == nil {
		return
	}
	if n.Tag == "input" && inputType(n) == "file" {
		_ = p.PutFiles(n, o.data.Files)
		return
	}
	text := ""
	for _, it := range o.data.Items {
		if it.Type == "text/plain" && it.File == "" {
			text = it.Data
		}
	}
	d, moves := p.outermost().dragging, p.movesText(docX, docY)
	focus := func() {
		if p.frames[currentFocus] == nil && n != currentFocus {
			p.dispatchFocus(currentFocus, n)
			res.Focus = n
		}
	}
	// cut takes the text from where it was.
	cut := func() bool {
		if !isEditableNode(d.in) {
			v, _ := p.Runtime.Call("__dragCut", p.JSDOM.ID(d.in))
			return v == true
		}
		if p.dispatchInputEvent(d.in, "beforeinput", "deleteByDrag", nil) {
			return false
		}
		e := p.editing(d.in)
		p.apply(d.in, change{from: e.from, to: e.to, kind: "deleteByDrag"})
		p.dispatchInputEvent(d.in, "input", "deleteByDrag", nil)
		return true
	}
	if !isEditableNode(n) {
		near, _, _, ok := p.textUnder(docX, docY)
		if !ok || !contains(n, near.n) {
			near = point{n, len(n.Children)}
		}
		b, _ := json.Marshal(o.data.Items)
		id := p.JSDOM.ID(n)
		v, _ := p.Runtime.Call("__dropAt", id, p.JSDOM.ID(near.n), near.off, text)
		if v != true || moves && !cut() {
			return
		}
		focus()
		_, _ = p.Runtime.Call("__dropIn", id, string(b), o.allowed())
		p.sel.stale = true
		return
	}
	p.LayoutBox(p.viewportW, currentFocus)
	t := p.linesOf(n)
	if text == "" || t == nil || p.composeEvent(n, "textInput", text) {
		return
	}
	at, _ := t.At(docX, docY-p.boxIndex().ShownAt(n, p.view()))
	if moves {
		from, to := 0, 0
		if d.in == n {
			e := p.editing(n)
			from, to = e.from, e.to
		}
		if !cut() {
			return
		}
		if at >= to {
			at -= to - from
		}
	}
	focus()
	e := p.editing(n)
	e.from, e.to, e.back = at, at, false
	c, ok := p.changeOf(n, KeyInputEvent{Text: text, Paste: true})
	if !ok {
		return
	}
	if c.kind = "insertFromDrop"; p.dispatchInputEvent(n, "beforeinput", c.kind, c.data) {
		return
	}
	p.apply(n, c)
	was := *e
	e.from, e.to = c.from, c.from+len([]rune(c.text))
	p.movedField(n, &was)
	_, _ = p.Runtime.Call("__dropField", p.JSDOM.ID(n))
	p.dispatchInputEvent(n, "input", c.kind, c.data)
}

// caretInSelected puts the caret where the mouse went down on selected text and came up
// again, which has let go of nothing.
func (p *Page) caretInSelected(docX, docY float64) {
	n := p.under(docX, docY)
	if isEditableNode(n) {
		if t := p.linesOf(n); t != nil {
			e := p.editing(n)
			was := *e
			e.from, _ = t.At(docX, docY-p.boxIndex().ShownAt(n, p.view()))
			e.to, e.back = e.from, false
			p.movedField(n, &was)
		}
		return
	}
	if near, _, _, ok := p.textUnder(docX, docY); ok {
		p.Select(near.n, near.off, near.n, near.off)
	}
}
