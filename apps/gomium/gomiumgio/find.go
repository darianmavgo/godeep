package gomiumgio

// Find in the page, as Chromium's find bar does it
// (chrome/browser/ui/views/find_bar_view.cc, find_bar_host.cc,
// chrome/browser/ui/find_bar/find_bar_controller.cc): a small bubble below the
// right end of the address field, over the page.

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/darianmavgo/gomium/web/content"
	weblayout "github.com/darianmavgo/gomium/web/layout"
)

const (
	findH       = unit.Dp(48)
	findText    = unit.Dp(218) // 30 characters, and 4 at each side
	findW       = unit.Dp(395)
	findBtn     = unit.Dp(32)
	findApart   = unit.Dp(5) // of the bubble from the match it makes room for
	findFromSel = 250        // characters of the selection that are looked for at most
)

// The colors of what is found (layout_theme.cc): the match one is at, and the others.
var (
	findHere  = color.NRGBA{R: 255, G: 150, B: 50, A: 255}
	findOther = color.NRGBA{R: 255, G: 255, A: 255}
)

type findState struct {
	open     bool
	input    widget.Editor
	prevBtn  widget.Clickable
	nextBtn  widget.Clickable
	closeBtn widget.Clickable
	around   int // the tag of the rest of the bubble

	query   string
	matches []content.Found
	cur     int // the match one is at, -1 before the first step
	boxRef  *weblayout.Box

	marks    []findMark // drawn over the page
	marksFor findMarksKey
}

func (f *findState) init() {
	f.input.SingleLine = true
	f.input.Submit = true
	f.cur = -1
}

func (f *findState) reset() {
	f.matches, f.marks = nil, nil
	f.cur = -1
	f.boxRef = nil
	f.query = ""
}

// OpenFind opens the bubble with its text marked: what is selected in the page,
// or what was looked for last, in this tab or another.
func (w *Tab) OpenFind(gtx layout.Context) {
	f := &w.find
	begins := !f.open
	f.open = true
	if begins && f.input.Len() == 0 {
		f.input.SetText(w.win.lastFind)
	}
	selected := false
	if begins && w.web.away == nil && w.web.page != nil {
		if s := strings.Join(strings.Fields(w.web.page.SelectedText()), " "); s != "" && utf8.RuneCountInString(s) <= findFromSel {
			f.input.SetText(s)
			selected = true
		}
	}
	gtx.Execute(key.FocusCmd{Tag: &f.input})
	f.input.SetCaret(f.input.Len(), 0)
	w.updateFindMatches(false)
	if selected && f.cur < 0 {
		f.cur = w.findFrom() // it is on the screen already
	}
}

// CloseFind closes the bubble. The match one was at stays selected.
func (w *Tab) CloseFind() {
	f := &w.find
	if f.open && f.cur >= 0 && f.cur < len(f.matches) && w.web.away == nil && w.web.page != nil {
		all := f.matches[f.cur].Pieces()
		a, b := all[0], all[len(all)-1]
		if w.web.page.SelectBetween(a.X, a.Y+a.H/2, b.X+b.W, b.Y+b.H/2) {
			w.web.dirtyPaint = true
		}
	}
	f.open = false
	f.reset()
}

// FindInWeb looks for query in the page and goes to the first match from what is
// on the screen. It returns how many there are.
func (w *Tab) FindInWeb(query string) int {
	w.find.open = true
	w.find.input.SetText(query)
	w.find.boxRef = nil
	w.updateFindMatches(true)
	return len(w.find.matches)
}

// FindStep goes to the next match (1) or the one before (-1).
func (w *Tab) FindStep(delta int) {
	f := &w.find
	n := len(f.matches)
	if n == 0 {
		return
	}
	if f.cur < 0 {
		f.cur = w.findFrom()
		if delta > 0 {
			delta--
		}
	}
	f.cur = ((f.cur+delta)%n + n) % n
	w.scrollToFindMatch()
}

// findFrom is the first match that is on the screen or after it.
func (w *Tab) findFrom() int {
	for i, m := range w.find.matches {
		if m.Y >= w.web.scrollY {
			return i
		}
	}
	return 0
}

// updateFindMatches looks again if the text or the page has changed. With goThere
// it goes to a match: the one it was at if that goes on to be one.
func (w *Tab) updateFindMatches(goThere bool) {
	f := &w.find
	if w.web.away != nil {
		if f.input.Text() != f.query {
			f.boxRef = nil // look when the page is back
		}
		return
	}
	q := f.input.Text()
	box := w.web.box
	if box == nil && w.web.page != nil {
		box = w.EnsureWebLayout(w.web.viewW, w.web.viewH)
	}
	if q == f.query && box == f.boxRef {
		return
	}
	var at *content.Found
	if f.cur >= 0 && f.cur < len(f.matches) {
		at = &f.matches[f.cur]
	}
	same := q == f.query
	f.query, f.boxRef = q, box
	was := f.cur
	f.matches = content.FindText(box, q)
	f.cur = -1
	if q != "" {
		w.win.lastFind = q
	}
	if len(f.matches) == 0 {
		return
	}
	if at != nil {
		for i, m := range f.matches {
			if math.Abs(m.X-at.X) < 0.5 && math.Abs(m.Y-at.Y) < 0.5 {
				f.cur = i
				break
			}
		}
		if f.cur < 0 && same { // the page has moved it
			f.cur = min(was, len(f.matches)-1)
		}
	}
	if goThere {
		if f.cur < 0 {
			f.cur = w.findFrom()
		}
		w.scrollToFindMatch()
	}
}

func (w *Tab) scrollToFindMatch() {
	if w.find.cur < 0 || w.find.cur >= len(w.find.matches) || !w.web.has() {
		return
	}
	m := w.find.matches[w.find.cur]
	vh := w.web.viewH
	if vh <= 0 {
		vh = 600
	}
	// One that isn't on the screen comes into its middle.
	if m.Y < w.web.scrollY || m.Y+m.H > w.web.scrollY+vh {
		w.scrollWebBy(max(0, m.Y+m.H/2-vh/2) - w.web.scrollY)
	}
	if vw := w.web.viewW; vw > 0 && (m.X < w.web.scrollX || m.X+m.W > w.web.scrollX+vw) {
		w.scrollAcross(max(0, m.X+m.W/2-vw/2)-w.web.scrollX, false)
	}
}

// findKeys does what the keys in the bubble's field are for.
func (w *Tab) findKeys(gtx layout.Context) {
	f := &w.find
	tag := &f.input
	filters := []event.Filter{
		key.Filter{Focus: tag, Name: key.NameReturn, Optional: key.ModShift | key.ModShortcut},
		key.Filter{Focus: tag, Name: key.NameEnter, Optional: key.ModShift | key.ModShortcut},
		key.Filter{Focus: tag, Name: key.NameHome, Required: key.ModShortcut},
		key.Filter{Focus: tag, Name: key.NameEnd, Required: key.ModShortcut},
	}
	for _, n := range []key.Name{key.NameUpArrow, key.NameDownArrow, key.NamePageUp, key.NamePageDown} {
		filters = append(filters, key.Filter{Focus: tag, Name: n})
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case key.NameReturn, key.NameEnter:
			switch {
			case e.Modifiers.Contain(key.ModShortcut):
				w.openFound(gtx)
				return
			case e.Modifiers.Contain(key.ModShift):
				w.FindStep(-1)
			default:
				w.updateFindMatches(false)
				w.FindStep(1)
			}
		default: // for the page
			w.web.scrollKeys = append(w.web.scrollKeys, e)
			w.runScrollKeys(gtx, w.web.viewH)
		}
	}
	for {
		ev, ok := f.input.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.ChangeEvent); ok {
			w.updateFindMatches(true)
		}
	}
}

// openFound closes the bubble and follows the link the match is in, if it is in one.
func (w *Tab) openFound(gtx layout.Context) {
	f := &w.find
	var to *content.Found
	if f.cur >= 0 && f.cur < len(f.matches) {
		to = &f.matches[f.cur]
	}
	w.CloseFind()
	gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
	if to == nil || w.web.away != nil {
		return
	}
	for n := to.Node; n != nil; n = n.Parent {
		if n.Tag == "a" && n.HasAttr("href") {
			w.ClickWeb(to.X+to.W/2, to.Y+to.H/2, 0)
			return
		}
	}
}

// findPlace is where the bubble is, below the tab strip: at the right end of the address
// field, or at the left of the match it would cover.
func (w *Tab) findPlace(gtx layout.Context) image.Rectangle {
	size := image.Pt(min(gtx.Dp(findW), gtx.Constraints.Max.X), gtx.Dp(findH))
	at := image.Pt(max(0, w.omni.rect.Max.X-size.X), w.omni.rect.Max.Y)
	r := image.Rectangle{Min: at, Max: at.Add(size)}
	if f := &w.find; f.cur >= 0 && f.cur < len(f.matches) && w.web.cacheScale > 0 {
		s := w.web.cacheScale
		m := f.matches[f.cur]
		x, y := w.viewX+int((m.X-w.web.scrollX)*s), w.viewY-gtx.Dp(stripH)+int((m.Y-w.web.scrollY)*s)
		hit := image.Rect(x, y, x+int(m.W*s), y+int(m.H*s))
		if left := x - size.X - gtx.Dp(findApart); hit.Overlaps(r) && left >= 0 {
			r = r.Add(image.Pt(left-r.Min.X, 0))
		}
	}
	return r
}

// findBubble draws the bubble over the page.
func (w *Tab) findBubble(gtx layout.Context) {
	f := &w.find
	if !f.open {
		return
	}
	if f.closeBtn.Clicked(gtx) {
		w.CloseFind()
		gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
		return
	}
	if w.findKeys(gtx); !f.open {
		return
	}
	if f.prevBtn.Clicked(gtx) {
		w.FindStep(-1)
	}
	if f.nextBtn.Clicked(gtx) {
		w.FindStep(1)
	}
	if w.web.box != f.boxRef {
		w.updateFindMatches(f.input.Text() != f.query)
	}
	r := w.findPlace(gtx)
	size := r.Size()
	button, side := gtx.Dp(findBtn), gtx.Dp(4)
	buttons := size.X - 3*(button+2*side) - gtx.Dp(8)
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &f.around, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && int(e.Position.X) < buttons {
			gtx.Execute(key.FocusCmd{Tag: &f.input})
		}
	}

	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	bg := w.pal.strip
	if w.pal.light {
		bg = w.pal.page
	}
	round := gtx.Dp(8)
	softShadow(gtx, size, round)
	rrect(gtx, size, round, bg)
	area := clip.UniformRRect(image.Rectangle{Max: size}, round).Push(gtx.Ops)
	event.Op(gtx.Ops, &f.around)
	pointer.CursorDefault.Add(gtx.Ops)
	area.Pop()

	line := buttons - gtx.Dp(9) // of the separator, with 8 at each side
	paint.FillShape(gtx.Ops, w.pal.ruleStrong, clip.Rect(image.Rect(line, gtx.Dp(10), line+max(1, gtx.Dp(1)), size.Y-gtx.Dp(10))).Op())

	count := ""
	if f.query != "" {
		count = strconv.Itoa(f.cur+1) + "/" + strconv.Itoa(len(f.matches))
	}
	end := line - gtx.Dp(8)
	if count != "" {
		cw := w.win.labelWidth(gtx, count, 12)
		w.win.labelMid(gtx, count, 12, w.pal.dim, image.Rect(end-cw, 0, end, size.Y))
		end -= cw
	}
	field := image.Rect(gtx.Dp(16), 0, max(gtx.Dp(17), end-gtx.Dp(16)), size.Y)
	func() {
		defer clip.Rect(field).Push(gtx.Ops).Pop()
		egtx := gtx
		egtx.Constraints = layout.Constraints{Min: image.Pt(field.Dx(), 0), Max: field.Size()}
		e := material.Editor(w.th, &f.input, "")
		e.Font, e.TextSize = prose, 12
		e.Font.Weight = font.Medium
		e.Color, e.SelectionColor = w.pal.ink, withAlpha(w.pal.accent, 0x60)
		m := op.Record(gtx.Ops)
		d := e.Layout(egtx)
		call := m.Stop()
		defer op.Offset(image.Pt(field.Min.X, (size.Y-d.Size.Y)/2)).Push(gtx.Ops).Pop()
		call.Add(gtx.Ops)
	}()

	can := f.input.Len() > 0 && len(f.matches) > 0
	x := buttons + side
	for _, b := range []struct {
		btn  *widget.Clickable
		icon string
		can  bool
		says string
	}{{&f.prevBtn, "findup", can, "Previous"}, {&f.nextBtn, "finddown", can, "Next"}, {&f.closeBtn, "closesmall", true, "Close find bar"}} {
		at := image.Rect(x, 0, x+button, button).Add(image.Pt(0, (size.Y-button)/2))
		col := w.pal.icon
		if !b.can {
			col = w.pal.off
		}
		w.win.iconButton(gtx, b.btn, at, b.icon, 24, button/2, color.NRGBA{}, col, b.can)
		w.win.hint(b.btn, b.says)
		x += button + 2*side
	}
}

// softShadow draws the shadow of something raised, of this size.
func softShadow(gtx layout.Context, size image.Point, round int) {
	n := gtx.Dp(10)
	for i := n; i > 0; i-- {
		at := op.Offset(image.Pt(-i, -i+gtx.Dp(3))).Push(gtx.Ops)
		rrect(gtx, size.Add(image.Pt(2*i, 2*i)), round+i, color.NRGBA{A: 7})
		at.Pop()
	}
}

// findMark is a piece of the page as it looks where something is found.
type findMark struct {
	at  image.Point // in the document, in the window's pixels
	img paint.ImageOp
}

// findMarksKey is what the marks were drawn for.
type findMarksKey struct {
	box    *weblayout.Box
	first  *content.Found
	query  string
	cur    int
	left   int
	top    int
	paints uint64
	scale  float64
	size   image.Point
}

// paintFindHighlights draws the matches that are on the screen: black on yellow,
// the one one is at on orange, whatever the page's colors are.
func (w *Tab) paintFindHighlights(gtx layout.Context, size image.Point, scale float64) {
	f, ws := &w.find, &w.web
	matches, cur := f.matches, f.cur
	if !f.open {
		if matches = nil; ws.away == nil && ws.page != nil { // what the developer tools look for
			matches, cur = ws.page.FoundNow()
		}
	}
	if len(matches) == 0 || ws.cacheImg == nil || !ws.cacheValid {
		return
	}
	k := findMarksKey{f.boxRef, &matches[0], f.query, cur, ws.cacheScrollX, ws.cacheScrollY, ws.paints, ws.cacheScale, ws.cacheSize}
	if k != f.marksFor {
		f.marksFor = k
		f.marks = f.marks[:0]
		mark := func(m *content.Found, col color.NRGBA) {
			for _, p := range m.Pieces() {
				s := ws.cacheScale
				r := image.Rect(int(math.Round(p.X*s)), int(math.Round(p.Y*s)), int(math.Round((p.X+p.W)*s)), int(math.Round((p.Y+p.H)*s)))
				r = r.Sub(image.Pt(ws.cacheScrollX, ws.cacheScrollY)).Intersect(image.Rectangle{Max: ws.cacheSize})
				if !r.Empty() {
					f.marks = append(f.marks, findMark{r.Min.Add(image.Pt(ws.cacheScrollX, ws.cacheScrollY)), paint.NewImageOp(blackOn(ws.cacheImg, r, col))})
				}
			}
		}
		for i := range matches {
			if i != cur {
				mark(&matches[i], findOther)
			}
		}
		if cur >= 0 {
			mark(&matches[cur], findHere)
		}
	}
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	left, top := int(math.Round(ws.scrollX*scale)), int(math.Round(ws.scrollY*scale))
	for _, m := range f.marks {
		at := op.Offset(m.at.Sub(image.Pt(left, top))).Push(gtx.Ops)
		m.img.Filter = paint.FilterNearest
		m.img.Add(gtx.Ops)
		area := clip.Rect{Max: m.img.Size()}.Push(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		area.Pop()
		at.Pop()
	}
}

// blackOn is the part r of img with its text in black on col. What the text is
// shows in how far a pixel is from the color that most of them have.
func blackOn(img *image.NRGBA, r image.Rectangle, col color.NRGBA) *image.RGBA {
	out := image.NewRGBA(image.Rectangle{Max: r.Size()})
	light := func(x, y int) int {
		p := img.Pix[img.PixOffset(x, y):]
		return (int(p[0])*54 + int(p[1])*183 + int(p[2])*19) >> 8
	}
	var often [256]int
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			often[light(x, y)]++
		}
	}
	back := 0
	for l, n := range often {
		if n > often[back] {
			back = l
		}
	}
	far := 0
	for l, n := range often {
		if n > 0 {
			far = max(far, l-back, back-l)
		}
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			ink := 0
			if far >= 16 {
				d := light(x, y) - back
				ink = max(d, -d) * 255 / far
			}
			out.SetRGBA(x-r.Min.X, y-r.Min.Y, color.RGBA{
				R: uint8(int(col.R) * (255 - ink) / 255),
				G: uint8(int(col.G) * (255 - ink) / 255),
				B: uint8(int(col.B) * (255 - ink) / 255), A: 255})
		}
	}
	return out
}
