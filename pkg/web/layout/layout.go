// Package layout builds a block and inline box tree from a DOM and computed
// styles. Floats, flex, grid, absolute positioning, and margin collapsing
// are not implemented. A specified height is a minimum so overflow stays visible.
package layout

import (
	"image"
	"image/color"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/raster"
)

// Box is a border box in document coordinates.
type Box struct {
	Node        *dom.Node
	Anon        bool // holds a parent's bare text; Style is the parent's
	Style       *css.Style
	X, Y        float64
	W, H        float64
	ContentW    float64
	ContentH    float64
	Pad         [4]float64 // top right bottom left
	BorderW     [4]float64
	Bar         [4]float64 // what scroll bars take of BorderW
	WindowBars  [2]float64 // of the page: what they take of the width and the height of the window
	Margin      [4]float64
	Focused     bool
	Pinned      bool        // it stays in place when the page scrolls
	across      float64     // how far PinAcross has moved it
	end         margins     // those at the bottom of what is in it, which stick out of it
	abs         []*absChild // the elements out of the flow that are placed in it
	CaretX      float64
	Button      float64     // how wide the button of a file field is
	ButtonIn    [2]float64  // how far its text is below its top, and how high it is, if the page gives it a style
	MediaFace   *skia.Face  // of the time in the controls of a video or sound
	CueFonts    *skia.Fonts // a video's, for its subtitles
	Legend      *Box        // the one in the top border of a fieldset
	CaretY      float64
	CaretH      float64
	Caption     [2]float64 // how much of the top and the bottom is a table's captions, which its background and border leave out
	moved       [2]float64 // how far position: relative and transform take it from its place
	clamped     float64    // the height of the first line that line-clamp leaves out
	Scrolled    [2]float64 // how far what is in it is scrolled
	sticky      []stuck    // what sticks in it when it is scrolled
	held        bool       // it's among the sticky ones of a box that scrolls
	stuck       [2]float64 // how far it is from its place then
	Merged      bool       // a cell whose borders are among its table's Rules
	Rules       []Rule
	Bare        bool      // it is seen from the side, so only what is in it is painted
	spaced      bool      // its Turn is that of the space it is in
	depth       float64   // how near it is to the eye there
	Between     []Rule    // the lines between columns of text. Those to the bottom of the content have no height
	GridCols    []float64 // how wide the columns of a grid are
	gridRows    []float64 // see GridRows
	cells       *gridCells
	shares      bool        // it is a subgrid
	rowsAsked   []gridShare // what a subgrid asks of the rows it shares
	least, most float64     // the least and the greatest height of its content
	tracks      *tracks     // the rows of a grid, or the lines of a flex box that wraps
	base        float64     // the baseline, when no line has it (an empty text field)
	strut       float64     // how high a line of a field is

	Children []*Box // in the order of the document
	Lines    []Line
	Layer    bool         // it's among the Layers of a box further out, and not painted with what holds it
	shape    *FloatShape  // that lines beside it go along
	goesBy   *Held        // what it goes by, if it is out of the flow
	Place    int32        // which of the places to try it is at, 1 for the first, 0 for its own
	over     int32        // the place in the top layer of what has no element: a menu
	rank     int32        // its place among the items it is painted with, 0 if that is the one in Children
	Layers   []Layer      // if it's a stacking context
	Inside   *Place       // where what is in it goes
	Turn     *Turn        // what a transform does to it, besides moving it
	Marked   *Mark        // a picture that is selected
	Lit      []*css.Style // of ::highlight() for a picture
	Image    image.Image
	On       *Line   // the line that the box of an inline element is on
	from     *call   // how it was laid out
	shut     shell   // whose what is in it is, until it is opened
	known    *memory // of the root
	empties  []spot  // inline elements that aren't on a line, since that would have nothing on it
}

// Line is one line box. Y is the top of the line in document coordinates.
type Line struct {
	Y, H, Baseline float64
	Runs           []Run
	Inlines        []Inline // the inline elements on it, outer ones first
	Full           float64  // its width before "…" took the place of its end, else 0
	Cleared        float64  // the room below it, up to where a <br> with clear goes on
}

// Run is text, an atomic image, or an atomic inline box (inline-block/inline-flex) on a line.
type Run struct {
	Text       string
	X, W       float64
	Face       *skia.Face
	Color      color.NRGBA
	Shadows    []css.BoxShadow
	Emphasis   *css.Emphasis   // the marks at its letters, nil if there are none
	Stroke     *css.TextStroke // the line around them, with its color, nil if there is none
	Img        image.Image
	ImgW, ImgH float64
	Y          float64    // the top of a picture
	Rise       float64    // how far its baseline is above the line's
	Box        *Box       // atomic inline box (inline-block, inline-flex, inline-table, inline-grid)
	Node       *dom.Node  // element the run came from (a text's parent, or the img/canvas)
	Style      *css.Style // computed style for replaced inline runs

	upright
	Marked     *Mark
	Lights     []Light      // of ::highlight(), from the lowest up
	Lit        []*css.Style // the same for a picture
	level      uint8        // odd: its text runs to the left
	order      int          // which of its line it is in the text, if that isn't its place
	hangs      bool         // a space past the end of the line that is still part of its element
	lead, drop float64      // from the start and the top of the run to its picture
}

// ByID finds a box whose element has id (including inline elements on lines).
func (b *Box) ByID(id string) *Box {
	if b == nil {
		return nil
	}
	if b.Node != nil && b.Node.Get("id") == id {
		return b
	}
	for _, line := range b.Lines {
		for _, run := range line.Runs {
			if run.Box != nil {
				if f := run.Box.ByID(id); f != nil {
					return f
				}
				continue
			}
			for n := run.Node; n != nil && n != b.Node; n = parent(n) {
				if n.Type == dom.TypeElement && n.Get("id") == id {
					return &Box{Node: n, X: run.X, Y: line.Y, W: run.W, H: line.H}
				}
			}
		}
	}
	for _, c := range b.Children {
		if f := c.ByID(id); f != nil {
			return f
		}
	}
	return nil
}

// Layout lays out the document at the given viewport width.
func Layout(doc *dom.Node, styles map[*dom.Node]*css.Style, replaced map[*dom.Node]image.Image, fonts *skia.Fonts, viewport float64) *Box {
	return LayoutWithFocus(doc, styles, replaced, fonts, viewport, nil)
}

// LayoutAfter is LayoutWithFocus for a page whose layout was last before: what is the
// same in it is laid out as it was. last is of no use then.
func LayoutAfter(last *Box, doc *dom.Node, styles map[*dom.Node]*css.Style, replaced map[*dom.Node]image.Image, fonts *skia.Fonts, viewport float64, focused *dom.Node) *Box {
	var m *memory
	if last != nil {
		m = last.known
	}
	return layoutPage(m, doc, styles, replaced, fonts, viewport, focused)
}

// LayoutWithFocus lays out the document and marks focused for caret/focus ring painting.
func LayoutWithFocus(doc *dom.Node, styles map[*dom.Node]*css.Style, replaced map[*dom.Node]image.Image, fonts *skia.Fonts, viewport float64, focused *dom.Node) *Box {
	return layoutPage(nil, doc, styles, replaced, fonts, viewport, focused)
}

func layoutPage(m *memory, doc *dom.Node, styles map[*dom.Node]*css.Style, replaced map[*dom.Node]image.Image, fonts *skia.Fonts, viewport float64, focused *dom.Node) *Box {
	if fonts == nil {
		fonts = skia.NewFonts()
	}
	if viewport < 1 {
		viewport = 1
	}
	el := doc
	if doc != nil && doc.Type == dom.TypeDocument {
		if h := doc.First("html"); h != nil {
			el = h
		} else {
			for _, c := range doc.Children {
				if c.Type == dom.TypeElement { // of an SVG document
					el = c
				}
			}
		}
	}
	for times := 0; ; times++ {
		b, e, w, h := layoutOnce(m, doc, el, styles, replaced, fonts, viewport, focused)
		if b == nil {
			return nil
		}
		m = e.memory
		boxes, window := b.barsChange(times == 0), e.windowChange(b, w, h, times == 0)
		if times > 4 || !boxes && !window {
			b.finish()
			return b
		}
	}
}

// layoutOnce lays the page out with the scroll bars that it is known to need. w
// and h are what they leave of the window.
func layoutOnce(m *memory, doc, el *dom.Node, styles map[*dom.Node]*css.Style, replaced map[*dom.Node]image.Image, fonts *skia.Fonts, viewport float64, focused *dom.Node) (b *Box, e *engine, w, h float64) {
	e = newEngine(m, doc, styles, replaced, fonts, viewport, focused)
	e.compare(el)
	barW, barH := e.windowRoom(el)
	viewport = max(1, viewport-barW)
	vh := e.windowH - barH
	e.leave(barW, barH)
	icbH := vh
	if icbH <= 0 {
		icbH = -1
	}
	e.spare = spareRooms.Get().(*rooms)
	b = e.layoutBlock(el, 0, 0, viewport, icbH)
	e.placeRest(b, viewport, vh)
	b.openAll()
	if b != nil {
		e.compared()
		b.known = e.memory
		b.WindowBars = [2]float64{barW, barH}
	}
	spareRooms.Put(e.spare)
	e.spare = new(rooms)
	return b, e, viewport, vh
}

// finish is what is left to do once nothing in b goes anywhere else.
func (b *Box) finish() {
	if b != nil {
		b.settled()
		b.unbar()
		findSticky(b)
		Stack(b)
		b.known.stay(b)
	}
}

// windowOf is the size of the window that the styles of doc were computed for.
func windowOf(doc *dom.Node, styles map[*dom.Node]*css.Style) (w, h float64) {
	if doc == nil {
		return (*css.Style)(nil).Window()
	}
	if st := styles[doc]; st != nil {
		return st.Window()
	}
	for _, c := range doc.Children {
		if st := styles[c]; st != nil {
			return st.Window()
		}
	}
	return (*css.Style)(nil).Window()
}

func newEngine(m *memory, doc *dom.Node, styles map[*dom.Node]*css.Style, replaced map[*dom.Node]image.Image, fonts *skia.Fonts, viewport float64, focused *dom.Node) *engine {
	vw, vh := windowOf(doc, styles)
	if m == nil || !m.fits(doc, fonts, viewport, vw, vh) {
		m = newMemory(doc, fonts, viewport, vw, vh)
	}
	m.times++
	return &engine{
		memory:    m,
		windowW:   vw,
		windowH:   vh,
		styles:    styles,
		replaced:  replaced,
		fonts:     fonts,
		focused:   focused,
		intrCache: m.asked,
		stands:    map[*dom.Node]upright{},
		tops:      m.tops,
		posCB:     [4]float64{0, 0, viewport, vh},
		quirks:    doc != nil && doc.LineQuirks(),
		old:       doc != nil && doc.Quirks(),
		doc:       doc,
		laid:      m.laid,
		kept:      m.kept,
		spare:     new(rooms),
	}
}

type intrKey struct {
	loose bool // without its own min-width and max-width
	inner bool // see part
	min   bool // min-content
	free  bool // without the width that node is given
	node  *dom.Node
	cbW   int64 // rounded to 0.25px to avoid float noise
}

type floatRect struct {
	side string // "left" or "right"
	x, y float64
	w, h float64
	// shape is what lines go along, nil if that is the whole rectangle.
	shape *floatShape
}

type engine struct {
	memory       *memory // of the layouts so far
	windowW      float64
	windowH      float64
	doc          *dom.Node
	tied         bool // something is placed by an anchor
	styles       map[*dom.Node]*css.Style
	cellStyles   map[cellKey]*css.Style
	pseudoMarker map[*dom.Node]*dom.Node
	pseudoBehind map[*dom.Node]*dom.Node
	pseudoAlt    map[*dom.Node]*dom.Node
	groupNames   map[*dom.Node]*dom.Node // the text of the names of groups in list boxes
	pseudoRuby   map[*dom.Node][]*dom.Node
	runs         map[*dom.Node][]*dom.Node // the texts of an item of a flex box or a grid, by the first
	numbers      map[*dom.Node]int         // of the items of the lists that have been counted
	counted      map[*dom.Node]bool
	contents     map[contentKey][]string // of counters and quotes, nil until one is asked for
	pseudoBefore map[*dom.Node]*dom.Node
	slots        map[*dom.Node]map[*dom.Node][]*dom.Node // what is in each slot, by shadow root
	pseudoAfter  map[*dom.Node]*dom.Node
	replaced     map[*dom.Node]image.Image
	fonts        *skia.Fonts
	focused      *dom.Node
	intrCache    map[intrKey]asked
	calls        []call // room for more of them
	laid         map[*dom.Node]*ways
	kept         map[*dom.Node][]*kept // the items that may be laid out the same way again
	inner        bool                  // see part
	posCB        [4]float64            // nearest positioned ancestor padding box [x, y, w, h]
	floats       []floatRect
	pending      []*absChild           // elements out of the flow that wait for the box they are placed in
	waited       int                   // how many have waited so far
	held         []*absChild           // those met on the line being put together
	inside       *dom.Node             // the positioned inline element whose content is being collected
	clamp        *int                  // lines left in the nearest box with -webkit-line-clamp
	definite     bool                  // the height of the box around is known, for margins
	stands       map[*dom.Node]upright // what standing has worked out
	subs         map[*dom.Node]*subgrid
	fill         *dom.Node // the form field that is about to be made as wide as what holds it
	inFlow       *dom.Node // the block that is about to be laid out between others
	tables       map[intrKey]*table
	anons        map[anonKey]*dom.Node
	item         *dom.Node // the item of a flex box or a grid that is about to be laid out
	tops         map[*dom.Node]knownTop
	wordsOf      map[wordsKey][]atom
	segments     map[*dom.Node][]segment
	byRoom       map[*dom.Node]bool
	spare        *rooms
	unstyled     *css.Style
	wholes       map[*css.Style]*css.Style // see whole
	quirks       bool                      // lines are as high as in quirks mode
	old          bool                      // the document is in quirks mode
}

func (e *engine) floatBoundsAt(y, h, left, right float64) (float64, float64) {
	return e.boundsAt(y, h, left, right, false)
}

// lineBoundsAt is floatBoundsAt for a line, which goes along the shapes of
// floats.
func (e *engine) lineBoundsAt(y, h, left, right float64) (float64, float64) {
	return e.boundsAt(y, h, left, right, true)
}

func (e *engine) boundsAt(y, h, left, right float64, line bool) (float64, float64) {
	if len(e.floats) == 0 {
		return left, right
	}
	if h < 1 {
		h = 1
	}
	availL, availR := left, right
	for _, f := range e.floats {
		if f.y+f.h <= y+0.01 || f.y >= y+h-0.01 {
			continue
		}
		if line && f.shape != nil {
			from, to, ok := f.shape.between(y-f.y, y+h-f.y)
			if !ok {
				continue
			}
			if f.side == "left" {
				f.w = min(f.w, to)
			} else {
				f.x = max(f.x, f.x+from)
			}
		}
		if f.side == "left" {
			if f.x+f.w > availL {
				availL = f.x + f.w
			}
		} else if f.side == "right" {
			if f.x < availR {
				availR = f.x
			}
		}
	}
	if availR < availL {
		availR = availL
	}
	return availL, availR
}

func (e *engine) nextFloatClearY(y float64, side string) float64 {
	res := y
	for _, f := range e.floats {
		if side == "both" || f.side == side {
			if f.y+f.h > res {
				res = f.y + f.h
			}
		}
	}
	return res
}

func (e *engine) nextFloatStepY(y, h float64) (float64, bool) {
	return e.stepY(y, h, false)
}

func (e *engine) stepY(y, h float64, line bool) (float64, bool) {
	if h < 1 {
		h = 1
	}
	best := math.Inf(1)
	found := false
	for _, f := range e.floats {
		if f.y+f.h > y+0.01 && f.y < y+h-0.01 {
			if line && f.shape != nil {
				return min(best, y+1), true // there may be room soon
			}
			if f.y+f.h < best {
				best = f.y + f.h
				found = true
			}
		}
	}
	return best, found
}

func (e *engine) findFloatY(startY, needW, h, left, right float64) (float64, float64, float64) {
	y := startY
	for iter := 0; iter < 64; iter++ {
		availL, availR := e.floatBoundsAt(y, h, left, right)
		if availR-availL >= needW-0.5 || (availL == left && availR == right) {
			return y, availL, availR
		}
		nextY, ok := e.nextFloatStepY(y, h)
		if !ok || nextY <= y {
			return y, availL, availR
		}
		y = nextY
	}
	availL, availR := e.floatBoundsAt(y, h, left, right)
	return y, availL, availR
}

// made is what a layout keeps with a node that it made up. It is there for as long as the
// node: a box that a later layout takes over may be placed again.
type made struct {
	style   *css.Style
	picture *css.BGLayer // for one that shows a picture of a style sheet
}

func (e *engine) style(n *dom.Node) *css.Style {
	if n != nil {
		if s, ok := e.styles[n]; ok && s != nil {
			if s.Display == "inline" && (isField(n) || n.Tag == "button") {
				s = e.whole(s)
			}
			if s.Bars.On {
				return e.barred(n, s)
			}
			return s
		}
		if m, ok := n.Made.(*made); ok {
			return m.style
		}
	}
	if e.unstyled == nil {
		e.unstyled = css.Initial()
	}
	return e.unstyled
}

// whole is the style of a field that is inline, which has a box in one piece all the same.
func (e *engine) whole(st *css.Style) *css.Style {
	cp := e.wholes[st]
	if cp == nil {
		own := *st
		own.Display = "inline-block"
		if cp = &own; e.wholes == nil {
			e.wholes = map[*css.Style]*css.Style{}
		}
		e.wholes[st] = cp
	}
	return cp
}

func (e *engine) layoutBlockIn(n *dom.Node, x, y, cbW, cbH float64) *Box {
	if n == nil || n.Type != dom.TypeElement {
		return nil
	}
	st := e.style(n)
	if st.Display == "none" {
		return nil
	}
	if n.Tag == "input" && strings.EqualFold(n.Get("type"), "hidden") {
		return nil
	}
	if cp := e.sized(n, st, cbW, cbW); cp != st {
		return e.layoutAs(n, cp, x, y, cbW, cbH)
	}
	if e.fill != n {
		if cp := e.shaped(n, st, cbW, cbH); cp != st {
			return e.layoutAs(n, cp, x, y, cbW, cbH)
		}
	}
	fill, inFlow, item := e.fill == n, e.inFlow == n, e.item == n
	e.fill, e.inFlow, e.item = nil, nil, nil
	font := st.FontSize
	pad := resolveSides(st.Padding, font, cbW)
	bw := st.BorderWidth
	var tbl *table
	if isTable(st) {
		if tbl = e.tableOf(n, cbW); tbl.collapse {
			bw, pad = tbl.border, [4]float64{}
		}
	}

	ml, mlAuto := marginUsed(st.Margin[3], font, cbW)
	mr, mrAuto := marginUsed(st.Margin[1], font, cbW)
	mt, _ := marginUsed(st.Margin[0], font, cbW)
	mb, _ := marginUsed(st.Margin[2], font, cbW)

	widthSet := false
	var contentW float64
	if st.Width.Unit != css.UnitAuto {
		if w, ok := css.Resolve(st.Width, font, cbW); ok {
			if st.BoxSizing == "border-box" {
				w -= pad[1] + pad[3] + bw[1] + bw[3]
				if w < 0 {
					w = 0
				}
			}
			contentW = w
			widthSet = true
		}
	}
	heightSet := false
	var specH float64
	if st.Height.Unit != css.UnitAuto {
		if h, ok := css.Resolve(st.Height, font, cbH); ok {
			if st.BoxSizing == "border-box" {
				h -= pad[0] + pad[2] + bw[0] + bw[2]
				if h < 0 {
					h = 0
				}
			}
			specH = h
			heightSet = true
		}
	}

	if st.HeightFills && cbH >= 0 {
		specH, heightSet = max(0, cbH-mt-mb-pad[0]-pad[2]-bw[0]-bw[2]), true
	}

	repl, isRepl := e.replacedElem(n)
	if isRepl {
		contentW, specH = replacedSize(n, st, repl, contentW, specH, widthSet, heightSet)
		if !widthSet && !heightSet && e.fluid(n, st) {
			w := max(0, cbW-ml-mr-bw[3]-bw[1]-pad[3]-pad[1])
			contentW, specH = w, specH*w/contentW
		}
		widthSet, heightSet = true, true
	}

	self := ""
	if !item {
		self = e.selfPlace(n, st)
	}
	if !widthSet {
		if mlAuto {
			ml = 0
		}
		if mrAuto {
			mr = 0
		}
		contentW = cbW - ml - mr - bw[3] - bw[1] - pad[3] - pad[1]
		if contentW < 0 {
			contentW = 0
		}
		if w, _, ok := e.fieldSize(n, st); ok && !fill {
			if !st.FieldByText || n.Tag != "textarea" || w < contentW { // else its lines wrap
				contentW = w
			}
			widthSet = true
		} else if !fill && (n.Tag == "button" || n.Tag == "select") {
			chrome := pad[1] + pad[3] + bw[1] + bw[3]
			contentW = max(0, e.shrunk(n, contentW+chrome, cbW)-chrome)
			widthSet = true
		} else if !widthSet && !item && (st.Float == "left" || st.Float == "right") {
			chrome := pad[1] + pad[3] + bw[1] + bw[3]
			contentW = max(0, e.shrunk(n, contentW+chrome, cbW)-chrome)
			widthSet = true
		} else if !fill && tbl == nil && self != "" {
			chrome := pad[1] + pad[3] + bw[1] + bw[3]
			contentW = max(0, e.shrunk(n, contentW+chrome, cbW)-chrome)
			widthSet = true
		}
	}
	if tbl != nil {
		contentW = tbl.tableWidth(contentW, widthSet || fill)
		widthSet = true
	}
	// Apply min-width / max-width constraints.
	if st.MaxWidth.Unit != css.UnitAuto {
		if mw, ok := css.Resolve(st.MaxWidth, font, cbW); ok {
			if st.BoxSizing == "border-box" {
				mw -= pad[1] + pad[3] + bw[1] + bw[3]
			}
			if mw >= 0 && contentW > mw {
				if isRepl && st.Height.Unit == css.UnitAuto && contentW > 0 {
					specH = specH * mw / contentW
				}
				contentW = mw
				widthSet = true
			}
		}
	}
	if tbl != nil {
		contentW = max(contentW, tbl.least)
	}
	if isRepl && st.MaxHeight.Unit != css.UnitAuto {
		if mh, ok := css.Resolve(st.MaxHeight, font, cbH); ok {
			if st.BoxSizing == "border-box" {
				mh -= pad[0] + pad[2] + bw[0] + bw[2]
			}
			if mh >= 0 && specH > mh {
				if st.Width.Unit == css.UnitAuto && specH > 0 && n.Tag != "iframe" {
					contentW = contentW * mh / specH
				}
				specH = mh
				heightSet = true
			}
		}
	}
	if st.MinWidth.Unit != css.UnitAuto {
		if mw, ok := css.Resolve(st.MinWidth, font, cbW); ok {
			if st.BoxSizing == "border-box" {
				mw -= pad[1] + pad[3] + bw[1] + bw[3]
			}
			if mw > contentW {
				contentW = mw
				widthSet = true
				if r := 0.0; isRepl && st.Height.Unit == css.UnitAuto {
					if r = styledRatio(n, st, repl); r > 0 {
						specH = contentW / r
					}
				}
			}
		}
	}
	if !heightSet && st.AspectRatio > 0 && contentW > 0 {
		if st.BoxSizing == "border-box" {
			totalW := contentW + pad[1] + pad[3] + bw[1] + bw[3]
			totalH := totalW / st.AspectRatio
			specH = totalH - pad[0] - pad[2] - bw[0] - bw[2]
			if specH < 0 {
				specH = 0
			}
		} else {
			specH = max(0, (contentW+st.BarRoom[1]+st.BarRoom[3])/st.AspectRatio-st.BarRoom[2])
		}
		heightSet = true
	}
	if widthSet {
		leftover := cbW - contentW - pad[3] - pad[1] - bw[3] - bw[1]
		if !mlAuto {
			leftover -= ml
		}
		if !mrAuto {
			leftover -= mr
		}
		switch {
		case mlAuto && mrAuto && leftover > 0:
			ml = leftover / 2
			mr = leftover - ml
		case mlAuto && leftover > 0:
			ml = leftover
		case mrAuto && leftover > 0:
			mr = leftover
		case !mlAuto && !mrAuto:
			how := aligned(self, leftover)
			switch side := e.sideOf(n, st); {
			case how == "center":
				ml += leftover / 2
			case how == "flex-end":
				ml += leftover
			case how != "" && !(how == "flex-start" || how == "baseline"):
			case how != "":
			case side == "center":
				ml += max(leftover, 0) / 2
			case side == "right" || side == "" && e.fromRight(n, st):
				ml += leftover
			}
		}
	}

	b := &Box{
		Node: n, Style: st,
		X: x + ml, Y: y + mt,
		Pad: pad, BorderW: bw, ContentW: contentW,
		Margin: [4]float64{mt, mr, mb, ml},
	}
	if isRepl {
		b.ContentH = specH
		b.W = contentW + pad[1] + pad[3] + bw[1] + bw[3]
		b.H = specH + pad[0] + pad[2] + bw[0] + bw[2]
		b.Image = repl
		if HasControls(n) {
			b.MediaFace = e.fonts.Face("Arial", 14, 400, false)
		}
		if n.Tag == "video" {
			b.CueFonts = e.fonts
		}
		if st.Position != "absolute" && st.Position != "fixed" && transformed(st) {
			b.moved[0], b.moved[1] = b.turn(st)
			shiftBox(b, b.moved[0], b.moved[1])
		}
		return b
	}

	contentX := b.X + bw[3] + pad[3]
	contentY := b.Y + bw[0] + pad[0]
	b.least = 0
	if mh, ok := css.Resolve(st.MinHeight, font, cbH); ok && st.MinHeight.Unit != css.UnitAuto {
		if st.BoxSizing == "border-box" {
			mh -= pad[0] + pad[2] + bw[0] + bw[2]
		}
		b.least = max(mh, 0)
	}
	b.most = math.Inf(1)
	if mh, ok := css.Resolve(st.MaxHeight, font, cbH); ok && st.MaxHeight.Unit != css.UnitAuto && (cbH >= 0 || st.MaxHeight.Unit != css.UnitPercent) {
		if st.BoxSizing == "border-box" {
			mh -= pad[0] + pad[2] + bw[0] + bw[2]
		}
		b.most = max(mh, b.least, 0)
	}
	childCBH, fills := -1.0, -1.0
	if heightSet {
		specH = max(min(specH, b.most), b.least) // what is in it goes by the height it gets
		childCBH = specH
	} else if e.old && !item && st.Height.Unit == css.UnitAuto {
		if childCBH = e.quirkyHeight(st, cbH); cbH >= 0 && fillsWindow(n, st) {
			fills = max(0, cbH-mt-mb-pad[0]-pad[2]-bw[0]-bw[2])
			childCBH = fills
		}
	}
	var contentH float64
	var absNodes []*dom.Node

	mark := len(e.pending)
	savedInside := e.inside
	e.inside = nil
	defer func() { e.inside = savedInside }()
	savedPosCB := e.posCB
	if holdsAbsolute(st) {
		padW := contentW + pad[1] + pad[3]
		padH := specH + pad[0] + pad[2]
		if !heightSet {
			padH = savedPosCB[3]
		}
		e.posCB = [4]float64{b.X + bw[3], b.Y + bw[0], padW, padH}
	}
	defer func() { e.posCB = savedPosCB }()

	establishesBFC := item || inColumns(st) || scrolls(st) ||
		st.Float == "left" || st.Float == "right" ||
		st.Position == "absolute" || st.Position == "fixed" ||
		st.Display == "inline-block" || flowRoot(st) || st.Display == "table" || st.Display == "inline-table" ||
		st.Display == "table-cell" || st.Display == "flex" || st.Display == "inline-flex" ||
		st.Display == "grid" || st.Display == "inline-grid" ||
		(n.Tag == "html" || n.Tag == "body")
	savedFloats, savedClamp := e.floats, e.clamp
	if establishesBFC {
		e.floats = nil
	}
	if st.LineClamp > 0 {
		left := st.LineClamp
		e.clamp = &left
	} else if establishesBFC {
		e.clamp = nil
	}
	defer func() {
		e.clamp = savedClamp
		if establishesBFC {
			e.floats = savedFloats
		}
	}()

	if leg := e.legendOf(n, st); leg != nil {
		back := e.raiseLegend(leg, pad[0]+bw[0], pad[0], contentW)
		defer back(b)
	}

	switch {
	case IsMenu(n):
		contentH = e.layoutMenu(b, n, st, contentX, contentY, contentW)
	case (n.Tag == "input" || n.Tag == "textarea") && !n.IsPicture():
		contentH = e.layoutInput(b, n, st, contentX, contentY, contentW, specH, heightSet)
	case isGauge(n): // what is in it is for browsers without them
	case tbl != nil:
		contentH = e.layoutTable(b, tbl, contentX, contentY, contentW, specH, heightSet, &absNodes)
	case st.Display == "grid" || st.Display == "inline-grid":
		contentH = e.layoutGrid(b, n, st, contentX, contentY, contentW, specH, heightSet, &absNodes)
	case st.Display == "flex" || st.Display == "inline-flex":
		contentH = e.layoutFlex(b, n, st, contentX, contentY, contentW, specH, heightSet, &absNodes)
	default:
		segs := e.partition(n)
		if inColumns(st) {
			contentH = e.columns(b, segs, st, contentX, contentY, contentW, specH, heightSet)
		} else if len(segs) == 1 && segs[0].block == nil {
			b.Lines = e.wrapLines(b, segs[0].inlines, st, contentX, contentY, contentW, childCBH)
			for _, ln := range b.Lines {
				if bottom := ln.Y + ln.H + ln.Cleared - contentY; bottom > contentH {
					contentH = bottom
				}
			}
			if (st.TrimOver != "" || st.TrimUnder != "") && len(b.Lines) > 0 {
				contentH = e.trimLines(b, st, contentY)
			}
		} else {
			contentH = e.flow(b, segs, st, contentX, contentY, contentW, childCBH, inFlow, heightSet)
		}
	}
	if establishesBFC && len(e.floats) > 0 {
		for _, f := range e.floats {
			if bottom := f.y + f.h - contentY; bottom > contentH {
				contentH = bottom
			}
		}
	}

	if contentH == 0 && len(b.Lines) == 0 && len(b.Children) == 0 && n.HasAttr("contenteditable") && !strings.EqualFold(n.Get("contenteditable"), "false") {
		contentH, _, _ = e.strut(st) // room for the first line that is typed
	}

	if fills >= 0 {
		if inFlow && opens(n, st) { // with the margins that stick out of it
			fills = cbH - e.topMargins(n, cbW).size() - b.end.with(mb).size() - pad[0] - pad[2] - bw[0] - bw[2]
		}
		contentH = max(contentH, fills)
	}
	natural := contentH
	// Content taller than a set height sticks out of the box. Tables grow, and
	// so does a box whose height comes from its aspect ratio, unless it clips.
	if !heightSet && n.Tag == "select" && !IsMenu(n) {
		size := 4
		if !n.HasAttr("multiple") || n.HasAttr("size") {
			size = attrInt(n, "size", 4)
		}
		face := e.styleFace(st)
		contentH = float64(size) * (face.Ascent + face.Descent + 2)
		b.Focused = n == e.focused
	} else if _, h, ok := e.fieldSize(n, st); ok && !heightSet && !(st.FieldByText && n.Tag == "textarea") {
		contentH = h
	}
	if !heightSet && st.ContainerType == "size" {
		contentH = 0
	} else if !heightSet && st.Contains(css.ContainSize) && !IsMenu(n) {
		contentH = st.Empty(1)
	}
	if heightSet && (specH > contentH || !growsWithContent(st)) {
		contentH = specH
	}
	// byContent is a limit that goes by what is in the box, or fills the one around it.
	byContent := func(l css.Length) float64 {
		if l.Unit == css.UnitStretch {
			if cbH < 0 {
				return contentH
			}
			return max(0, cbH-b.Margin[0]-b.Margin[2]-pad[0]-pad[2]-bw[0]-bw[2])
		}
		return natural
	}
	if st.MaxHeight.ByContent() {
		contentH = min(contentH, byContent(st.MaxHeight))
	} else if st.MaxHeight.Unit != css.UnitAuto {
		if mh, ok := css.Resolve(st.MaxHeight, font, cbH); ok && mh >= 0 {
			if st.BoxSizing == "border-box" {
				mh -= pad[0] + pad[2] + bw[0] + bw[2]
			}
			if mh >= 0 && contentH > mh {
				contentH = mh
			}
		}
	}
	if st.MinHeight.ByContent() {
		contentH = max(contentH, byContent(st.MinHeight))
	} else if st.MinHeight.Unit != css.UnitAuto {
		if mh, ok := css.Resolve(st.MinHeight, font, cbH); ok {
			if st.BoxSizing == "border-box" {
				mh -= pad[0] + pad[2] + bw[0] + bw[2]
			}
			if mh > contentH {
				contentH = mh
			}
		}
	}
	if !equal(contentH, natural) {
		b.end = margins{} // the end of what is in it isn't at its bottom, so their margins don't touch
	}
	if st.Display == "list-item" && !st.ListInside {
		if h, moved := e.marker(b, n, st, contentX, contentY); !heightSet {
			contentH = max(contentH+moved, h)
		}
	}
	// A button's content is in the middle of it. Flex and grid place their own.
	if n.Tag == "button" && contentH > natural && !strings.HasSuffix(st.Display, "flex") && !strings.HasSuffix(st.Display, "grid") {
		shiftBoxContents(b, 0, (contentH-natural)/2)
	}
	// So is the line of a field.
	if IsMenu(n) {
		_, h, _ := e.fieldSize(n, st)
		shiftBoxContents(b, 0, max(0, contentH-h)/2)
	} else if _, h, ok := e.fieldSize(n, st); ok && n.Tag == "input" {
		if heightSet {
			h = specH
		}
		shiftBoxContents(b, 0, max(0, contentH-h)/2)
	}
	if how := st.AlignContent; how != "" && how != "normal" && (contentH > natural || st.AlignUnsafe) && asBlock(st.Display) && n.Tag != "button" && !inColumns(st) {
		one := tracks{size: []float64{natural}, how: how}
		shiftBoxContents(b, 0, one.spread(contentH - natural)[0])
	}
	b.ContentH = contentH
	b.W = contentW + pad[1] + pad[3] + bw[1] + bw[3]
	b.H = contentH + pad[0] + pad[2] + bw[0] + bw[2]

	if len(absNodes) > 0 {
		defer e.rankItems(b, n, st)
	}
	for _, an := range absNodes {
		e.holdItem(an, b, contentX, contentY)
	}
	e.placeAll(b, mark)

	if d := relativeOffset(st, cbW, cbH); d != [2]float64{} {
		shiftBox(b, d[0], d[1])
		b.moved = d
	}
	if st.Position != "absolute" && st.Position != "fixed" && st.Transform != "" && st.Transform != "none" {
		if tdx, tdy := b.turn(st); tdx != 0 || tdy != 0 {
			shiftBox(b, tdx, tdy)
			b.moved[0], b.moved[1] = b.moved[0]+tdx, b.moved[1]+tdy
		}
	}
	return b
}

// relativeOffset is how far position: relative takes something from its place.
func relativeOffset(st *css.Style, cbW, cbH float64) [2]float64 {
	if st.Position != "relative" {
		return [2]float64{}
	}
	dx, dy := 0.0, 0.0
	if st.Left.Unit != css.UnitAuto {
		if v, ok := css.Resolve(st.Left, st.FontSize, cbW); ok {
			dx = v
		}
	} else if st.Right.Unit != css.UnitAuto {
		if v, ok := css.Resolve(st.Right, st.FontSize, cbW); ok {
			dx = -v
		}
	}
	if st.Top.Unit != css.UnitAuto {
		if v, ok := css.Resolve(st.Top, st.FontSize, cbH); ok {
			dy = v
		}
	} else if st.Bottom.Unit != css.UnitAuto {
		if v, ok := css.Resolve(st.Bottom, st.FontSize, cbH); ok {
			dy = -v
		}
	}
	return [2]float64{dx, dy}
}

func (e *engine) layoutInput(b *Box, n *dom.Node, st *css.Style, contentX, contentY, contentW, specH float64, heightSet bool) float64 {
	inType := strings.ToLower(strings.TrimSpace(n.Get("type")))
	if n == e.focused {
		b.Focused = true
	}
	_, ownH, _ := e.fieldSize(n, st)
	if n.Tag == "input" && (inType == "checkbox" || inType == "radio" || inType == "range" || inType == "color") {
		return ownH
	}
	if inType == "file" && st.Appearance != "base" {
		e.layoutFile(b, n, st, contentX, contentY, contentW)
		return ownH
	}
	if n.Tag == "input" && IsDate(n) {
		h := ownH
		if heightSet {
			h = specH
		}
		e.layoutDate(b, n, st, contentX, contentY, h)
		return ownH
	}
	strutH, strutA, _ := e.strut(st)
	face := e.styleFace(st)
	val := n.Get("value")
	if n.Tag == "textarea" {
		val = n.AreaText()
	}
	if n.Suggested != "" {
		val = n.Suggested
	}
	isPlaceholder := false
	display := val
	col := st.Color
	isBtn := n.Tag == "input" && (inType == "submit" || inType == "button" || inType == "reset")
	if display == "" {
		if isBtn {
			display = buttonLabel(n)
		} else {
			display = n.Get("placeholder")
			isPlaceholder = true
			col = placeholderColor
			if st.Placeholder != nil {
				col = st.Placeholder.Color
				col.A = uint8(math.Round(float64(col.A) * st.Placeholder.Opacity))
			}
		}
	} else if n.Tag == "input" && inType == "password" {
		display = strings.Repeat("•", utf8.RuneCountInString(val))
	}
	lineY := contentY
	if n.Tag == "input" && heightSet {
		lineY = contentY + (specH-strutH)*0.5
	}
	b.base = lineY + strutA
	if isBtn {
		if display != "" && contentW > 0 {
			w := face.Measure(display)
			b.Lines = []Line{{Y: lineY, H: strutH, Baseline: lineY + strutA, Runs: []Run{{
				Text: display, X: contentX + max(0, (contentW-w)*0.5), W: w, Face: face, Color: col, Node: n,
			}}}}
		}
		return ownH
	}
	base := st
	if isPlaceholder {
		in := *st
		if st.Placeholder != nil {
			in = *st.Placeholder
			in.TextAlign, in.WhiteSpace = st.TextAlign, st.WhiteSpace
		}
		in.Color = col
		base = &in
	}
	if inType == "number" && st.Appearance != "none" && st.Appearance != "textfield" {
		contentW = max(0, contentW-barWidth) // where its arrows show
	}
	b.strut = strutH
	if st.FieldByText {
		contentW += 0.25 // words by themselves come out a little wider than together
	}
	e.fieldLines(b, n, base, display, contentX, lineY, contentW)
	if b.Focused {
		if isPlaceholder {
			display = ""
		}
		t := b.EditText(display)
		b.CaretX, b.CaretY, b.CaretH = t.Caret(t.Len())
	}
	if st.FieldByText && n.Tag == "textarea" {
		rows := len(b.Lines)
		if display == "" || strings.HasSuffix(display, "\n") {
			rows++
		}
		return strutH * float64(rows)
	}
	return ownH
}

func splitMinMaxArgs(s string) (string, string, bool) {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:]), true
			}
		}
	}
	return "", "", false
}

// intrinsicBorderBoxWidth returns the preferred (max-content) border-box width
// of element n, used for shrink-to-fit sizing in flex items and positioned boxes.
func (e *engine) intrinsicBorderBoxWidth(n *dom.Node, cbW float64) float64 {
	if n == nil || n.Type != dom.TypeElement {
		return 0
	}
	key := e.widthKey(n, cbW, false)
	if v, ok := e.told(key, cbW); ok {
		return v.w
	}
	v := e.intrinsicBorderBoxWidthUncached(n, cbW)
	e.learn(key, asked{w: v, room: cbW})
	return v
}

func (e *engine) intrinsicBorderBoxWidthUncached(n *dom.Node, cbW float64) float64 {
	st := e.style(n)
	if st.Display == "none" {
		return 0
	}
	st = e.shaped(n, e.sized(n, st, cbW, math.Inf(1)), cbW, -1)
	pad := resolveSides(st.Padding, st.FontSize, e.part(cbW))
	nested := e.inner
	defer e.asksIn()()
	bw := st.BorderWidth
	chrome := pad[1] + pad[3] + bw[1] + bw[3]

	clamp := func(total float64) float64 {
		if st.MaxWidth.Unit != css.UnitAuto && !(nested && st.MaxWidth.OfRoom()) {
			if mw, ok := css.Resolve(st.MaxWidth, st.FontSize, cbW); ok {
				if st.BoxSizing != "border-box" {
					mw += chrome
				}
				if total > mw {
					total = mw
				}
			}
		}
		if st.MinWidth.Unit != css.UnitAuto && !(nested && st.MinWidth.OfRoom()) {
			if mw, ok := css.Resolve(st.MinWidth, st.FontSize, cbW); ok {
				if st.BoxSizing != "border-box" {
					mw += chrome
				}
				if total < mw {
					total = mw
				}
			}
		}
		if total < chrome {
			total = chrome
		}
		return total
	}

	if isTable(st) {
		t := e.tableOf(n, cbW)
		if t.collapse {
			chrome = t.border[1] + t.border[3]
		}
		if w := st.Width; w.Unit != css.UnitAuto && !w.OfRoom() {
			if v, ok := css.Resolve(w, st.FontSize, cbW); ok {
				if st.BoxSizing != "border-box" {
					v += chrome
				}
				return max(clamp(v), t.least+chrome)
			}
		}
		return max(clamp(t.most+chrome), t.least+chrome)
	}
	// Per CSS Sizing L3, percentage widths behave as auto during intrinsic sizing.
	if st.Width.Unit != css.UnitAuto && !st.Width.OfRoom() {
		if w, ok := css.Resolve(st.Width, st.FontSize, cbW); ok {
			if st.BoxSizing != "border-box" {
				w += chrome
			}
			return clamp(w)
		}
	}
	if st.ContainerType != "" {
		return clamp(chrome) // what is in it depends on its width, not the other way round
	}
	if st.Contains(css.ContainSize | css.ContainInline) {
		return clamp(chrome + st.Empty(0))
	}
	if repl, ok := e.replacedElem(n); ok {
		var sh float64
		hs := false
		around := -1.0
		if st.Height.OfRoom() || st.MaxHeight.OfRoom() {
			around = e.highAround(n)
		}
		if st.Height.Unit != css.UnitAuto && (!st.Height.OfRoom() || around >= 0) {
			if v, vok := css.Resolve(st.Height, st.FontSize, around); vok && v >= 0 {
				if st.BoxSizing == "border-box" {
					v = math.Max(0, v-pad[0]-pad[2]-bw[0]-bw[2])
				}
				sh, hs = v, true
			}
		}
		iw, ih := replacedSize(n, st, repl, 0, sh, false, hs)
		if st.MaxHeight.Unit != css.UnitAuto && (!st.MaxHeight.OfRoom() || around >= 0) {
			mh, mok := css.Resolve(st.MaxHeight, st.FontSize, around)
			if st.BoxSizing == "border-box" {
				mh = max(0, mh-pad[0]-pad[2]-bw[0]-bw[2])
			}
			if mok && mh >= 0 && ih > mh && ih > 0 {
				iw = iw * mh / ih
			}
		}
		if !hs && e.fluid(n, st) {
			iw = 0
		}
		return clamp(iw + chrome)
	}
	if w, _, ok := e.fieldSize(n, st); ok {
		return clamp(w + chrome)
	}
	if st.Display == "flex" || st.Display == "inline-flex" {
		isCol := st.FlexDirection == "column" || st.FlexDirection == "column-reverse"
		var items []*dom.Node
		var collectIntrFlex func(parent *dom.Node)
		collectIntrFlex = func(parent *dom.Node) {
			for _, c := range e.flexKids(parent) {
				if c.Type == dom.TypeElement {
					cst := e.style(c)
					if cst.Display == "none" || cst.Position == "absolute" || cst.Position == "fixed" {
						continue
					}
					if cst.Display == "contents" {
						collectIntrFlex(c)
						continue
					}
					items = append(items, c)
				} else {
					items = append(items, c)
				}
			}
		}
		collectIntrFlex(n)
		if isCol {
			maxW := 0.0
			for _, it := range items {
				w := e.intrinsicItemWidth(it, st, cbW)
				if w > maxW {
					maxW = w
				}
			}
			return clamp(maxW + chrome)
		}
		sum := 0.0
		for i, it := range items {
			sum += e.intrinsicItemWidth(it, st, cbW)
			if i+1 < len(items) {
				sum += st.ColGap.In(0)
			}
		}
		return clamp(sum + chrome)
	}
	if st.Display == "grid" || st.Display == "inline-grid" {
		return clamp(e.gridContentWidth(n, st, cbW, false) + chrome)
	}

	segs := e.partition(n)
	maxW := 0.0
	line := 0.0 // floats stand side by side, with text beside them
	for _, seg := range segs {
		if seg.block != nil {
			cst := e.style(seg.block)
			ml, _ := marginUsed(cst.Margin[3], cst.FontSize, 0)
			mr, _ := marginUsed(cst.Margin[1], cst.FontSize, 0)
			w := e.intrinsicBorderBoxWidth(seg.block, cbW) + ml + mr
			if cst.Clear == "left" || cst.Clear == "right" || cst.Clear == "both" {
				line = 0
			}
			if cst.Float == "left" || cst.Float == "right" {
				line += max(w, 0)
				maxW = max(maxW, line)
				continue
			}
			maxW = max(maxW, w)
			line = 0
			continue
		}
		line += max(e.intrinsicInlineWidth(seg.inlines, cbW)+e.indent(seg.inlines, st, 0), 0)
		maxW = max(maxW, line)
	}
	if inColumns(st) {
		maxW = max(maxW, st.ColumnWidth)
		if n := float64(st.ColumnCount); n > 0 {
			maxW = maxW*n + columnGap(st, 0)*(n-1)
		}
	}
	return clamp(maxW + chrome)
}

func (e *engine) intrinsicItemWidth(it *dom.Node, parentSt *css.Style, cbW float64) float64 {
	if it.Type == dom.TypeElement {
		cst := e.style(it)
		ml, _ := marginUsed(cst.Margin[3], cst.FontSize, e.part(cbW))
		mr, _ := marginUsed(cst.Margin[1], cst.FontSize, e.part(cbW))
		return e.intrinsicBorderBoxWidth(it, cbW) + ml + mr
	}
	return e.intrinsicInlineWidth(e.texts(it), cbW)
}

func (e *engine) layoutFlex(b *Box, n *dom.Node, st *css.Style, contentX, contentY, contentW, specH float64, heightSet bool, absNodes *[]*dom.Node) float64 {
	var items []*dom.Node
	var collectFlexItems func(parent *dom.Node)
	collectFlexItems = func(parent *dom.Node) {
		for _, c := range e.flexKids(parent) {
			if c.Type == dom.TypeElement {
				cst := e.style(c)
				if cst.Display == "none" {
					continue
				}
				if cst.Display == "contents" {
					collectFlexItems(c)
					continue
				}
				if cst.Position == "absolute" || cst.Position == "fixed" {
					*absNodes = append(*absNodes, c)
					continue
				}
				items = append(items, c)
			} else {
				items = append(items, c)
			}
		}
	}
	collectFlexItems(n)
	if len(items) == 0 {
		return 0
	}
	isCol := st.FlexDirection == "column" || st.FlexDirection == "column-reverse"
	gap := st.ColGap.In(contentW)
	if isCol {
		if gap = st.RowGap.In(0); heightSet {
			gap = st.RowGap.In(specH)
		}
	}
	// Sort flex items stably by CSS order when any item sets a non-zero order.
	hasOrder := false
	for _, it := range items {
		if it.Type == dom.TypeElement && e.style(it).Order != 0 {
			hasOrder = true
			break
		}
	}
	if hasOrder {
		sort.SliceStable(items, func(i, j int) bool {
			oi, oj := 0, 0
			if items[i].Type == dom.TypeElement {
				oi = e.style(items[i]).Order
			}
			if items[j].Type == dom.TypeElement {
				oj = e.style(items[j]).Order
			}
			return oi < oj
		})
	}
	if st.FlexDirection == "column-reverse" {
		for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
			items[i], items[j] = items[j], items[i]
		}
	}

	if isCol {
		cy := contentY
		var boxes []*Box
		var nodes []*dom.Node // of each box
		for idx, it := range items {
			var child *Box
			if it.Type == dom.TypeElement {
				cst := e.style(it)
				align := st.AlignItems
				if cst.AlignSelf != "" && cst.AlignSelf != "auto" {
					align = cst.AlignSelf
				}
				mlAuto := cst.Margin[3].Unit == css.UnitAuto
				mrAuto := cst.Margin[1].Unit == css.UnitAuto
				itemCBW := contentW
				if (align != "stretch" || mlAuto || mrAuto) && cst.Width.Unit == css.UnitAuto {
					ml, _ := marginUsed(cst.Margin[3], cst.FontSize, contentW)
					mr, _ := marginUsed(cst.Margin[1], cst.FontSize, contentW)
					iw := e.intrinsicBorderBoxWidth(it, contentW) + ml + mr
					if iw > 0 && iw < itemCBW {
						itemCBW = iw
					} else if iw > itemCBW {
						itemCBW = max(itemCBW, e.minContentWidth(it, contentW)+ml+mr) // it sticks out
					}
				}
				itemCBH := -1.0
				if heightSet {
					itemCBH = specH
				}
				if align == "stretch" && !mlAuto && !mrAuto {
					e.fill = it
				}
				e.item = it
				child = e.layoutBlock(it, contentX, cy, itemCBW, itemCBH)
			} else {
				itemW := contentW
				if st.AlignItems != "stretch" {
					if iw := e.intrinsicInlineWidth(e.texts(it), contentW); iw > 0 && iw < itemW {
						itemW = iw
					}
				}
				lines := e.wrapLines(b, e.texts(it), st, contentX, cy, itemW, -1)
				if len(lines) > 0 {
					h := lines[len(lines)-1].Y + lines[len(lines)-1].H - cy
					child = &Box{Anon: true, Style: st, X: contentX, Y: cy, W: itemW, H: h, ContentW: itemW, ContentH: h, Lines: lines}
				}
			}
			if child == nil {
				continue
			}
			intoColumn(child, st, contentX, contentW)
			nodes = append(nodes, it)
			boxes = append(boxes, child)
			b.Children = append(b.Children, child)
			cy += child.Margin[0] + child.H + child.Margin[2]
			if idx+1 < len(items) {
				cy += gap
			}
		}
		usedH := cy - contentY
		availH := usedH
		if heightSet {
			availH = specH
		} else if h, ok := e.basisHeight(boxes, gap); ok {
			availH = h
		}
		availH = max(min(availH, b.most), b.least)
		if strings.HasPrefix(st.FlexWrap, "wrap") && len(boxes) > 1 && (heightSet || usedH > b.most) {
			room := -1.0
			if heightSet {
				room = specH
			}
			if lines, longest := columnLines(boxes, st.FlexDirection == "column-reverse", availH, gap, room); len(lines) > 1 {
				if !heightSet {
					availH = max(longest, b.least)
				}
				return e.wrapColumn(b, nodes, boxes, lines, contentX, contentY, contentW, availH, gap, room)
			}
		}
		if len(boxes) > 0 && (heightSet || !equal(availH, usedH)) {
			room := -1.0
			if heightSet {
				room = specH
			}
			usedH = e.alongColumn(boxes, st, contentY, availH, gap, room)
		}
		return usedH
	}

	// Row flexbox layout: split the items into lines by their hypothetical
	// sizes, then resolve the lengths of each line (CSS Flexbox 9.7).
	flex := make([]flexItem, len(items))
	for i, it := range items {
		cp := e.shapedByRow(it, st, contentW, specH, heightSet)
		if cp == nil {
			flex[i] = e.flexItem(it, contentW)
			continue
		}
		e.with(it, cp, func() { flex[i] = e.flexItem(it, contentW) })
	}

	type flexLine struct {
		start, end int
	}
	var lines []flexLine
	wrap := st.FlexWrap == "wrap" || st.FlexWrap == "wrap-reverse"
	if !wrap {
		lines = []flexLine{{0, len(items)}}
	} else {
		start := 0
		lineW := 0.0
		for i := range items {
			w := flex[i].hypothetical()
			need := w
			if i > start {
				need += gap
			}
			if i > start && lineW+need > contentW+0.5 {
				lines = append(lines, flexLine{start, i})
				start = i
				lineW = w
			} else {
				lineW += need
			}
		}
		lines = append(lines, flexLine{start, len(items)})
		if st.FlexWrap == "wrap-reverse" {
			for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
				lines[i], lines[j] = lines[j], lines[i]
			}
		}
	}

	if st.FlexDirection == "row-reverse" { // each line runs from right to left
		for _, l := range lines {
			slices.Reverse(items[l.start:l.end])
			slices.Reverse(flex[l.start:l.end])
		}
	}

	rowGap := st.RowGap.In(0)
	if heightSet {
		rowGap = st.RowGap.In(specH)
	}
	cy := contentY
	flexCBH := -1.0
	if heightSet {
		flexCBH = specH
	}
	var rows tracks
	for _, fl := range lines {
		lineItems := items[fl.start:fl.end]
		nItems := len(lineItems)
		totalGap := gap * float64(max(nItems-1, 0))
		availW := contentW - totalGap
		if availW < 0 {
			availW = 0
		}
		baseW := resolveFlex(flex[fl.start:fl.end], availW)

		cx := contentX
		maxH := 0.0
		var boxes []*Box
		for i, it := range lineItems {
			var child *Box
			if it.Type == dom.TypeElement {
				child = e.layoutFlexItem(it, cx, cy, baseW[i], contentW, flexCBH)
			} else {
				wrapped := e.wrapLines(b, e.texts(it), st, cx, cy, baseW[i], -1)
				if len(wrapped) > 0 {
					h := wrapped[len(wrapped)-1].Y + wrapped[len(wrapped)-1].H - cy
					child = &Box{Anon: true, Style: st, X: cx, Y: cy, W: baseW[i], H: h, ContentW: baseW[i], ContentH: h, Lines: wrapped}
				}
			}
			if child == nil {
				continue
			}
			boxes = append(boxes, child)
			b.Children = append(b.Children, child)
			if chH := child.Margin[0] + child.H + child.Margin[2]; chH > maxH {
				maxH = chH
			}
			cx += child.Margin[3] + child.W + child.Margin[1]
			if i+1 < nItems {
				cx += gap
			}
		}
		maxH = max(maxH, alignBaselines(boxes, st))
		usedW := cx - contentX
		extraW := contentW - usedW
		if extraW > 0 && len(boxes) > 0 {
			autoHoriz := 0
			for _, ch := range boxes {
				if own(ch) != nil {
					if own(ch).Margin[3].Unit == css.UnitAuto {
						autoHoriz++
					}
					if own(ch).Margin[1].Unit == css.UnitAuto {
						autoHoriz++
					}
				}
			}
			if autoHoriz > 0 {
				each := extraW / float64(autoHoriz)
				dx := 0.0
				for _, ch := range boxes {
					if own(ch) != nil && own(ch).Margin[3].Unit == css.UnitAuto {
						dx += each
						ch.Margin[3] += each
					}
					if dx != 0 {
						shiftBox(ch, dx, 0)
					}
					if own(ch) != nil && own(ch).Margin[1].Unit == css.UnitAuto {
						dx += each
						ch.Margin[1] += each
					}
				}
			} else {
				justify(boxes, mainJustify(st), extraW, 0)
			}
		} else {
			justify(boxes, mainJustify(st), extraW, 0)
		}
		for _, ch := range boxes {
			rows.items = append(rows.items, trackItem{box: ch, start: len(rows.size), span: 1})
		}
		rows.size = append(rows.size, maxH)
		cy += maxH + rowGap
	}
	usedH := cy - rowGap - contentY
	if !wrap { // the one line is as high as the box
		crossH := usedH
		if heightSet {
			crossH = specH
		}
		rows.size[0] = max(min(crossH, b.most), b.least)
	} else {
		rows.how, rows.gap = st.AlignContent, rowGap
		if st.FlexWrap == "wrap-reverse" {
			rows.how = opposite(rows.how)
		}
		rows.share = make([]float64, len(rows.size))
		for i := range rows.share {
			rows.share[i] = 1
		}
		b.tracks = &rows
	}
	at := make([]float64, len(rows.size)) // how far each line moves
	if wrap {
		room := usedH
		if heightSet {
			room = specH
		}
		at = rows.spread(max(min(room, b.most), b.least) - usedH)
	}
	for _, it := range rows.items {
		{
			ch, crossH := it.box, rows.size[it.start]
			shiftBox(ch, 0, at[it.start])
			mtAuto := own(ch) != nil && own(ch).Margin[0].Unit == css.UnitAuto
			mbAuto := own(ch) != nil && own(ch).Margin[2].Unit == css.UnitAuto
			free := crossH - ch.Margin[0] - ch.H - ch.Margin[2]
			if mtAuto || mbAuto {
				switch free := max(free, 0); {
				case mtAuto && mbAuto:
					shiftBox(ch, 0, free/2)
				case mtAuto:
					shiftBox(ch, 0, free)
				}
				continue
			}
			align := st.AlignItems
			if own(ch) != nil && own(ch).AlignSelf != "" && own(ch).AlignSelf != "auto" {
				align = own(ch).AlignSelf
			}
			switch aligned(align, free) {
			case "stretch", "":
				if own(ch) == nil || own(ch).Height.Unit == css.UnitAuto {
					e.stretchTo(ch, crossH-ch.Margin[0]-ch.Margin[2], crossH)
				}
			case "center":
				shiftBox(ch, 0, free/2)
			case "flex-end":
				shiftBox(ch, 0, free)
			}
		}
	}
	return usedH
}

func shiftBoxContents(b *Box, dx, dy float64) {
	if b == nil || (dx == 0 && dy == 0) {
		return
	}
	if b.Focused {
		b.CaretX += dx
		b.CaretY += dy
	}
	shiftLines(b.Lines, dx, dy)
	if b.base != 0 {
		if b.base += dy; b.base == 0 {
			b.base = 1e-9 // at the top of the page, which isn't none
		}
	}
	if b.shut.of != nil {
		b.shut.by[0] += dx
		b.shut.by[1] += dy
		return
	}
	for i := range b.empties {
		b.empties[i].x += dx
		b.empties[i].y += dy
	}
	for _, c := range b.Children {
		shiftBox(c, dx, dy)
	}
}

func shiftBox(b *Box, dx, dy float64) {
	if b == nil || (dx == 0 && dy == 0) {
		return
	}
	b.X += dx
	b.Y += dy
	shiftBoxContents(b, dx, dy)
}

func replacedTag(tag string) bool {
	return tag == "img" || tag == pictureTag || tag == "canvas" || tag == "video" || tag == "svg" || tag == "audio" || tag == "iframe"
}

// isReplaced reports whether n is laid out as a picture and not by what is in it.
func (e *engine) isReplaced(n *dom.Node) bool {
	return (replacedTag(n.Tag) || n.IsPicture() || e.contentPic(n) != nil) && !e.showsAlt(n)
}

func (e *engine) replacedElem(n *dom.Node) (image.Image, bool) {
	if !e.isReplaced(n) {
		return nil, false
	}
	return e.picture(n), true
}

// styledRatio is the shape that aspect-ratio gives n, 0 if n goes by its own.
func styledRatio(n *dom.Node, st *css.Style, img image.Image) float64 {
	if st.AspectAuto && n.Tag != "iframe" {
		w, h := intrinsic(n, img)
		if Pictured(n) && img != nil {
			if skia.NaturalOf(img, float64(n.Density)).Ratio > 0 {
				return 0
			}
		} else if w > 0 && h > 0 {
			return 0
		}
	}
	return st.AspectRatio
}

func replacedSize(n *dom.Node, st *css.Style, img image.Image, specW, specH float64, wSet, hSet bool) (float64, float64) {
	if z := st.Zoomed(); z != 1 {
		plain := css.Style{AspectRatio: st.AspectRatio, AspectAuto: st.AspectAuto}
		w, h := replacedSize(n, &plain, img, specW/z, specH/z, wSet, hSet)
		return w * z, h * z
	}
	if r := styledRatio(n, st, img); r > 0 && !(wSet && hSet) {
		if hSet {
			return specH * r, specH
		}
		if !wSet {
			plain := css.Style{}
			specW, _ = replacedSize(n, &plain, img, 0, 0, false, false)
		}
		return specW, specW / r
	}
	if n.Tag == "iframe" { // its size says nothing about its shape
		if !wSet {
			specW = 300
		}
		if !hSet {
			specH = 150
		}
		return specW, specH
	}
	if Pictured(n) && img != nil {
		return pictureSize(skia.NaturalOf(img, float64(n.Density)), specW, specH, wSet, hSet)
	}
	iw, ih := intrinsic(n, img)
	if w, h := svgShape(n); img != nil && w > 0 && h > 0 {
		iw, ih = max(iw, 1), max(iw, 1)*h/w // the picture of it has whole pixels
	}
	switch {
	case wSet && hSet:
		return specW, specH
	case wSet && iw > 0 && ih > 0:
		return specW, ih * specW / iw
	case hSet && iw > 0 && ih > 0:
		return iw * specH / ih, specH
	case wSet:
		return specW, ih
	case hSet:
		return iw, specH
	default:
		return iw, ih
	}
}

// pictureSize is the size of a picture in an img of which style gives some.
func pictureSize(n skia.Natural, specW, specH float64, wSet, hSet bool) (float64, float64) {
	w, h := n.Size()
	switch {
	case wSet && hSet:
		return specW, specH
	case wSet && n.Ratio > 0:
		return specW, specW / n.Ratio
	case hSet && n.Ratio > 0:
		return specH * n.Ratio, specH
	case wSet:
		return specW, h
	case hSet:
		return w, specH
	}
	return w, h
}

// svgShape is the shape of an svg element that doesn't say how large it is:
// that of its viewBox.
func svgShape(n *dom.Node) (w, h float64) {
	if n.Tag != "svg" {
		return 0, 0
	}
	_, wide := attrPx(n, "width")
	_, high := attrPx(n, "height")
	vb := strings.Fields(strings.ReplaceAll(n.Get("viewBox"), ",", " "))
	if wide && high || len(vb) != 4 {
		return 0, 0
	}
	w, _ = strconv.ParseFloat(vb[2], 64)
	h, _ = strconv.ParseFloat(vb[3], 64)
	return w, h
}

func intrinsic(n *dom.Node, img image.Image) (float64, float64) {
	aw, aok := attrPx(n, "width")
	ah, bok := attrPx(n, "height")
	var iw, ih float64
	if img != nil {
		b := img.Bounds()
		iw, ih = float64(b.Dx()), float64(b.Dy())
		if Pictured(n) {
			iw, ih = skia.NaturalOf(img, float64(n.Density)).Size()
		}
	}
	if n.Tag == "canvas" || (n.Tag == "video" && img == nil) {
		if !aok {
			aw, aok = 300, true
		}
		if !bok {
			ah, bok = 150, true
		}
	}
	if n.Tag == "svg" && img == nil { // it draws nothing, but takes its room
		if vb := strings.Fields(strings.ReplaceAll(n.Get("viewBox"), ",", " ")); len(vb) == 4 {
			iw, _ = strconv.ParseFloat(vb[2], 64)
			ih, _ = strconv.ParseFloat(vb[3], 64)
		}
		switch {
		case aok && bok:
			return aw, ah
		case iw <= 0 || ih <= 0:
			if !aok {
				aw = 300
			}
			if !bok {
				ah = 150
			}
			return aw, ah
		case aok:
			return aw, ih * aw / iw
		case bok:
			return iw * ah / ih, ah
		}
		return iw, ih
	}
	switch {
	case Pictured(n) && img != nil && iw > 0 && ih > 0:
		return iw, ih // the attributes are its width and height in CSS
	case aok && bok:
		return aw, ah
	case img != nil && aok && iw > 0:
		return aw, ih * aw / iw
	case img != nil && bok && ih > 0:
		return iw * ah / ih, ah
	case img != nil && (iw > 0 || ih > 0):
		return iw, ih
	case n.Tag == "canvas" || n.Tag == "video":
		return 300, 150
	case aok:
		return aw, 0
	case bok:
		return 0, ah
	default:
		return 0, 0
	}
}

func attrPx(n *dom.Node, name string) (float64, bool) {
	s := strings.TrimSpace(strings.TrimSuffix(strings.ToLower(n.Get(name)), "px"))
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

type segment struct {
	block   *dom.Node
	inlines []*dom.Node
}

func (e *engine) pseudoNode(host *dom.Node, tag string, pst *css.Style, cache *map[*dom.Node]*dom.Node) *dom.Node {
	if *cache == nil {
		*cache = map[*dom.Node]*dom.Node{}
	}
	if pn, ok := (*cache)[host]; ok {
		return pn
	}
	pn := &dom.Node{Type: dom.TypeElement, Tag: tag, Parent: host}
	(*cache)[host] = pn
	pn.Made = &made{style: pst}
	for i, text := range e.content(host, tag, pst) {
		if i > 0 {
			pn.Children = append(pn.Children, e.pictureNode(pn, &pst.ContentPics[i-1], css.Anonymous(pst, "inline")))
		}
		if text != "" {
			pn.Children = append(pn.Children, &dom.Node{Type: dom.TypeText, Text: text, Parent: pn})
		}
	}
	return pn
}

// folded gives the children of the details element n that have a place: its first
// summary and, if it is open, the rest. That is in one box, its
// ::details-content, which shows if n sets out its children as items.
func (e *engine) folded(n *dom.Node, kids []*dom.Node) []*dom.Node {
	var out, rest []*dom.Node
	for _, c := range kids {
		if len(out) == 0 && c.Type == dom.TypeElement && c.Tag == "summary" {
			out = append(out, c)
		} else {
			rest = append(rest, c)
		}
	}
	if !n.HasAttr("open") || len(rest) == 0 {
		return out
	}
	if d := e.style(n).Display; strings.HasSuffix(d, "flex") || strings.HasSuffix(d, "grid") {
		return append(out, e.anonymous(n, rest, "block"))
	}
	return append(out, rest...)
}

// groupName is the line with the name of n, an optgroup in a list box.
func (e *engine) groupName(n *dom.Node) *dom.Node {
	text := e.groupNames[n]
	if text == nil {
		if text = (&dom.Node{Type: dom.TypeText, Parent: n}); e.groupNames == nil {
			e.groupNames = map[*dom.Node]*dom.Node{}
		}
		e.groupNames[n] = text
	}
	text.Text = n.Get("label")
	line := e.anonymous(n, []*dom.Node{text}, "block")
	text.Parent = line
	st, em := line.Made.(*made).style, e.style(n).FontSize
	st.WhiteSpace = "pre"
	st.Padding = [4]css.Length{{}, {Unit: css.UnitPx, Value: 2}, {Unit: css.UnitPx, Value: 1}, {Unit: css.UnitPx, Value: 2}}
	st.MinHeight = css.Length{Unit: css.UnitPx, Value: 1.2 * em}
	return line
}

func (e *engine) composedChildren(n *dom.Node) []*dom.Node {
	if n == nil {
		return nil
	}
	if e.showsAlt(n) {
		return e.altText(n)
	}
	var kids []*dom.Node
	kids = e.flat(n)
	if n.Tag == "ruby" {
		kids = e.ruby(n, kids)
	} else if n.Tag == "details" && n.NS == "" {
		kids = e.folded(n, kids)
	} else if n.Tag == "optgroup" && n.NS == "" {
		kids = append([]*dom.Node{e.groupName(n)}, kids...)
	}
	kids = e.withBackdrops(kids)
	if n.Type == dom.TypeElement {
		if st := e.styles[n]; st != nil && (st.Before != nil || st.After != nil || st.ListInside && st.Display == "list-item") {
			out := make([]*dom.Node, 0, len(kids)+3)
			if m := e.markerInside(n, st); m != nil {
				out = append(out, m)
			}
			if st.Before != nil {
				out = append(out, e.pseudoNode(n, "::before", st.Before, &e.pseudoBefore))
			}
			out = append(out, kids...)
			if st.After != nil {
				out = append(out, e.pseudoNode(n, "::after", st.After, &e.pseudoAfter))
			}
			return out
		}
	}
	return kids
}

// flat are the children of n in the flat tree: those of its shadow tree with
// what is in the slots, or for a slot that makes a box what is in it.
func (e *engine) flat(n *dom.Node) []*dom.Node {
	kids := n.Children
	if n.ShadowRoot != nil {
		kids = n.ShadowRoot.Children
	}
	if n.Tag == "slot" && n.Type == dom.TypeElement {
		kids = e.assigned(n)
	}
	for i, c := range kids {
		if c.Tag == "slot" && c.Type == dom.TypeElement {
			return e.unslot(slices.Clone(kids[:i]), kids[i:])
		}
	}
	return kids
}

// unslot appends kids to out, and for slots without a box what is in them.
func (e *engine) unslot(out, kids []*dom.Node) []*dom.Node {
	for _, c := range kids {
		if c.Tag != "slot" || c.Type != dom.TypeElement {
			out = append(out, c)
		} else if d := e.style(c).Display; d == "contents" {
			out = e.unslot(out, e.assigned(c))
		} else if d != "none" {
			out = append(out, c)
		}
	}
	return out
}

// assigned is what is in a slot: the children of the host that name it, or
// else what the slot itself has.
func (e *engine) assigned(slot *dom.Node) []*dom.Node {
	root := slot.Root()
	if root.ShadowHost == nil {
		return slot.Children
	}
	if root.Manual != nil {
		if in := slot.AssignedNodes(); len(in) > 0 {
			return in
		}
		return slot.Children
	}
	in, ok := e.slots[root]
	if !ok {
		in = map[*dom.Node][]*dom.Node{}
		for _, c := range root.ShadowHost.Children {
			if s := c.AssignedSlot(); s != nil {
				in[s] = append(in[s], c)
			}
		}
		if e.slots == nil {
			e.slots = map[*dom.Node]map[*dom.Node][]*dom.Node{}
		}
		e.slots[root] = in
	}
	if kids := in[slot]; len(kids) > 0 {
		return kids
	}
	return slot.Children
}

func (e *engine) containsBlock(n *dom.Node) bool {
	if n == nil || n.Type != dom.TypeElement {
		return false
	}
	if st := e.style(n); st.Display == "none" || isAtomicInlineDisplay(st.Display) || outOfFlow(st) {
		// An atomic inline (inline-block, inline-flex, ...) is one box on its
		// parent's line: block descendants (Material buttons' absolutely
		// positioned ripple layers) stay inside it and never split the line.
		return false
	}
	for _, c := range e.composedChildren(n) {
		if c.Type == dom.TypeElement && floats(e.style(c)) {
			continue // it goes beside the line it is on
		}
		if e.isBlock(c) || e.containsBlock(c) {
			return true
		}
	}
	return false
}

// isAtomicInlineDisplay reports whether display makes an atomic inline-level
// box: laid out as a unit (Run.Box) inside its parent's inline flow.
func isAtomicInlineDisplay(d string) bool {
	switch d {
	case "inline-block", "inline-flex", "inline-grid", "inline-table":
		return true
	}
	return false
}

// partition is the blocks in n and the runs of inline content between them.
func (e *engine) partition(n *dom.Node) []segment {
	segs, ok := e.segments[n]
	if !ok {
		segs = e.partitionUncached(n)
		if e.segments == nil {
			e.segments = map[*dom.Node][]segment{}
		}
		e.segments[n] = segs
	}
	return segs
}

func (e *engine) partitionUncached(n *dom.Node) []segment {
	hasBlock := false
	for _, c := range e.composedChildren(n) {
		if e.isBlock(c) || e.containsBlock(c) || e.isTablePart(c) {
			hasBlock = true
			break
		}
	}
	var segs []segment
	var inl []*dom.Node
	space := func(c *dom.Node) bool { return c.Type == dom.TypeText && strings.TrimSpace(c.Text) == "" }
	flush := func() {
		for i := len(inl) - 1; hasBlock && i >= 0 && (space(inl[i]) || isEdge(inl[i])); i-- {
			if space(inl[i]) {
				inl = slices.Delete(inl, i, i+1)
			}
		}
		if len(inl) == 0 {
			return
		}
		segs = append(segs, segment{inlines: append([]*dom.Node(nil), inl...)})
		inl = nil
	}
	inLine := func(p *dom.Node) bool { return p != n && e.style(p).Display == "inline" }
	var addChildren func(parent *dom.Node)
	addChildren = func(parent *dom.Node) {
		closedDetails := parent.Type == dom.TypeElement && parent.Tag == "details" && !parent.HasAttr("open")
		var parts []*dom.Node // of a table that isn't there
		for _, c := range append(slices.Clip(e.composedChildren(parent)), nil) {
			if e.isTablePart(c) && !outOfFlow(e.style(c)) {
				if len(parts) == 0 && !inLine(parent) {
					flush()
				}
				parts = append(parts, c)
				continue
			}
			if len(parts) > 0 && (c == nil || !space(c)) {
				if inLine(parent) {
					inl = append(inl, e.anonymous(parent, parts, "inline-table"))
				} else {
					segs = append(segs, segment{block: e.anonymous(parent, parts, "table")})
				}
				parts = nil
			}
			if c == nil || len(parts) > 0 {
				continue
			}
			if closedDetails && (c.Type != dom.TypeElement || c.Tag != "summary") {
				continue
			}
			if len(inl) > 0 && c.Type == dom.TypeElement && floats(e.style(c)) {
				inl = append(inl, c) // it goes beside the line it is on
				continue
			}
			if e.isBlock(c) {
				flush()
				segs = append(segs, segment{block: c})
				continue
			}
			if c.Type == dom.TypeElement && e.style(c).Display == "none" {
				continue
			}
			if c.Type == dom.TypeElement && e.containsBlock(c) {
				if e.style(c).Display == "contents" {
					addChildren(c)
					continue
				}
				inl = append(inl, edgeNode(c, beginTag))
				addChildren(c)
				inl = append(inl, edgeNode(c, endTag))
				continue
			}
			if hasBlock && onlyEdges(inl) && space(c) {
				continue // next to a block it shows nothing
			}
			inl = append(inl, c)
		}
	}
	addChildren(n)
	flush()
	return segs
}

// floats reports whether something with this style goes to a side.
func floats(st *css.Style) bool {
	return st.Display != "none" && !outOfFlow(st) && (st.Float == "left" || st.Float == "right")
}

func (e *engine) isBlock(n *dom.Node) bool {
	if n == nil || n.Type != dom.TypeElement {
		return false
	}
	st := e.style(n)
	if st.Display == "none" {
		return false
	}
	if outOfFlow(st) {
		return false // it stands on the line, and takes no room there
	}
	if n.Tag == "br" {
		return false // whatever its style says
	}
	if st.Float == "left" || st.Float == "right" {
		return true
	}
	switch st.Display {
	case "block", "flex", "grid", "table", "list-item":
		return true
	}
	return e.isReplaced(n) && (tablePart(st.Display) || st.Display == "table-caption") && !e.isTablePart(n)
}

// isTablePart reports whether n is a row, a cell, a group of rows or a caption, which has
// to be in a table.
func (e *engine) isTablePart(n *dom.Node) bool {
	if n == nil || n.Type != dom.TypeElement || n.Tag == "br" {
		return false
	}
	d := e.style(n).Display
	return (tablePart(d) || d == "table-caption") && (d == "table-cell" || !e.isReplaced(n)) // a picture isn't a row
}

func resolveSides(sides [4]css.Length, font, cbW float64) [4]float64 {
	var out [4]float64
	for i, l := range sides {
		if l.Unit == css.UnitAuto {
			continue
		}
		if v, ok := css.Resolve(l, font, cbW); ok {
			out[i] = v
		}
	}
	return out
}

func marginUsed(l css.Length, font, cbW float64) (v float64, auto bool) {
	if l.Unit == css.UnitAuto {
		return 0, true
	}
	v, _ = css.Resolve(l, font, cbW)
	return v, false
}

func (e *engine) strut(st *css.Style) (h, ascent, descent float64) {
	face := e.styleFace(st)
	explicitLH := false
	switch st.LineHeight.Unit {
	case css.UnitPx:
		h = st.LineHeight.Value
		explicitLH = true
	case css.UnitNumber:
		h = st.LineHeight.Value * st.FontSize
		explicitLH = true
	case css.UnitEm:
		h = st.LineHeight.Value * st.FontSize
		explicitLH = true
	case css.UnitRem:
		h = st.LineHeight.Value * css.RootFontSize
		explicitLH = true
	case css.UnitPercent:
		h = st.LineHeight.Value / 100.0 * st.FontSize
		explicitLH = true
	default:
		h = face.Ascent + face.Descent + face.LineGap
	}
	if h < 0 {
		h = 0
	}
	if explicitLH {
		h = math.Floor(h*64+1e-6) / 64 // Chromium counts lengths in parts of 64
	}
	extra := h - (face.Ascent + face.Descent)
	if !explicitLH && extra < 0 {
		extra = 0
		h = face.Ascent + face.Descent
	}
	ascent = face.Ascent + halfLeading(face, extra)
	return h, ascent, h - ascent
}

// normalLine reports whether lines are as high as the fonts on them say.
func normalLine(st *css.Style) bool {
	switch st.LineHeight.Unit {
	case css.UnitPx, css.UnitNumber, css.UnitEm, css.UnitRem, css.UnitPercent:
		return false
	}
	return true
}

// collect is what nodes put on lines. The caller releases it.
func (e *engine) collect(nodes []*dom.Node, cbW, cbH float64, forMeasure bool) []atom {
	out := e.atomRoom()
	for _, n := range nodes {
		e.collectOne(n, cbW, cbH, forMeasure, &out)
	}
	e.acrossElements(out)
	return out
}

func (e *engine) collectOne(n *dom.Node, cbW, cbH float64, forMeasure bool, out *[]atom) {
	if n == nil {
		return
	}
	if n.Type == dom.TypeText {
		st := e.style(parent(n))
		start := len(*out)
		*out = append(*out, e.words(n, st)...)
		if !forMeasure && len(*out) > start {
			u := e.standing(parent(n))
			for i := start; i < len(*out); i++ {
				(*out)[i].upright = u
			}
		}
		return
	}
	if n.Type != dom.TypeElement {
		return
	}
	if isEdge(n) {
		room := cbW
		if forMeasure {
			room = 0
		}
		margin, inner := e.edgeSides(n, room)
		of, u := n.Parent, upright{}
		st := e.style(of)
		if !forMeasure && !e.quirks {
			u = e.standing(of)
		}
		add := func(w float64, n *dom.Node) {
			*out = append(*out, atom{kind: atomGap, st: st, face: e.styleFace(st), advance: w, node: n, upright: u})
		}
		if n.Tag == endTag {
			add(inner, of)
		}
		if margin != 0 {
			add(margin, parent(of))
		}
		if n.Tag == beginTag {
			add(inner, of)
		}
		return
	}
	st := e.style(n)
	if st.Display == "none" {
		return
	}
	if n.Tag == "input" && strings.EqualFold(n.Get("type"), "hidden") {
		return
	}
	if outOfFlow(st) && n.Tag != "br" {
		if !forMeasure {
			inside := e.inside
			if n.Top != 0 || inside != nil && st.Position == "fixed" && !holdsFixed(e.style(inside)) { // the page, or a box around, holds it
				inside = nil
			}
			e.held = append(e.held, &absChild{node: n, box: &Box{Node: n, Style: st}, at: len(*out), inside: inside})
		}
		return
	}
	if n.Tag == "br" {
		a := atom{kind: atomBreak, st: st, node: n}
		if !forMeasure { // it stands like the text around it, whatever its style says
			a.face, a.upright = e.styleFace(e.style(parent(n))), e.standing(parent(n))
		}
		*out = append(*out, a)
		return
	}
	if n.Tag == "wbr" {
		*out = append(*out, atom{kind: atomChance, st: st, wrap: e.wraps(n)})
		return
	}
	if floats(st) {
		a := atom{kind: atomFloat, st: st, node: n}
		if forMeasure {
			defer e.asksIn()()
			ml, _ := marginUsed(st.Margin[3], st.FontSize, 0)
			mr, _ := marginUsed(st.Margin[1], st.FontSize, 0)
			a.w = e.intrinsicBorderBoxWidth(n, cbW) + ml + mr
		} else if a.box = e.layoutBlock(n, 0, 0, cbW, cbH); a.box != nil {
			a.w = a.box.Margin[3] + a.box.W + a.box.Margin[1]
		}
		*out = append(*out, a)
		return
	}
	side := cbW // what margins and padding are parts of
	if forMeasure {
		side = 0
	}
	framedPicture := false // it's laid out as a box
	if e.isReplaced(n) {
		if st.Display == "block" {
			return
		}
		if forMeasure && (st.Height.OfRoom() || st.MaxHeight.OfRoom() || st.MinHeight.OfRoom()) {
			cbH = e.highAround(n)
		}
		img := e.picture(n)
		w, h := replacedSize(n, st, img, 0, 0, false, false)
		fluid := e.fluid(n, st)
		// While the room is being worked out, there is nothing to take a part of.
		given := func(l css.Length) bool {
			return l.Unit != css.UnitAuto && !(forMeasure && l.OfRoom())
		}
		if given(st.Width) || st.Height.Unit != css.UnitAuto {
			var sw, sh float64
			ws, hs := false, false
			if given(st.Width) {
				if v, ok := css.Resolve(st.Width, st.FontSize, cbW); ok {
					sw, ws = v, true
				}
			}
			if st.Height.Unit != css.UnitAuto {
				if v, ok := css.Resolve(st.Height, st.FontSize, cbH); ok {
					sh, hs = v, true
				}
			}
			fluid = fluid && !ws && !hs
			w, h = replacedSize(n, st, img, sw, sh, ws, hs)
		}
		if fluid && forMeasure {
			w = 0
		} else if fluid {
			m := resolveSides(st.Margin, st.FontSize, side)
			room := max(0, cbW-m[1]-m[3])
			w, h = room, h*room/w
		}
		was := w
		w, h = pictureLimits(st, w, h, cbW, cbH, given)
		if w > was && st.Height.Unit == css.UnitAuto && st.AspectRatio > 0 {
			if r := styledRatio(n, st, img); r > 0 {
				h = w / r
			}
		}
		m := resolveSides(st.Margin, st.FontSize, side)
		framedPicture = framed(st) || HasControls(n) || n.Tag == "video" || n.State&dom.Broken != 0
		if !framedPicture {
			a := atom{kind: atomImage, st: st, img: img, w: m[3] + w + m[1], h: h, margin: m, node: n, wrap: e.wraps(n)}
			if !forMeasure {
				a.upright = e.standingBox(n, st, m[0]+h+m[2], 0)
				a.moved = relativeOffset(st, cbW, cbH)
			}
			*out = append(*out, a)
			return
		}
	}
	if framedPicture || st.Display == "inline-block" || st.Display == "inline-flex" || st.Display == "inline-table" || st.Display == "inline-grid" ||
		st.Display == "block" || st.Display == "flex" || st.Display == "table" || st.Display == "grid" {
		ml, _ := marginUsed(st.Margin[3], st.FontSize, side)
		mr, _ := marginUsed(st.Margin[1], st.FontSize, side)
		if forMeasure {
			defer e.asksIn()()
			w := e.intrinsicBorderBoxWidth(n, cbW) + ml + mr
			*out = append(*out, atom{kind: atomBox, st: st, w: w, node: n, wrap: e.wraps(n)})
			return
		}
		slotW := cbW
		if st.Width.Unit == css.UnitAuto && !(framedPicture && e.fluid(n, st)) {
			slotW = max(0, e.shrunk(n, cbW-ml-mr, cbW)+ml+mr)
		}
		if (isField(n) || n.Tag == "button") && partOfRoom(st) && st.Margin[1].Unit != css.UnitAuto && st.Margin[3].Unit != css.UnitAuto {
			slotW = cbW // it knows its width
		}
		as := st
		if slotW != cbW && !isTable(st) && !framedPicture && !isField(n) && n.Tag != "button" && (slotW > cbW || partOfRoom(st)) {
			// Parts of the room are parts of cbW all the same.
			cp := *st
			cp.Width = css.Length{Unit: css.UnitPx, Value: max(0, slotW-ml-mr)}
			if st.BoxSizing != "border-box" {
				pad := resolveSides(st.Padding, st.FontSize, cbW)
				cp.Width.Value = max(0, cp.Width.Value-pad[1]-pad[3]-st.BorderWidth[1]-st.BorderWidth[3])
			}
			as, slotW = &cp, cbW
		}
		var child *Box
		if as == st {
			child = e.layoutBlock(n, 0, 0, slotW, cbH)
		} else {
			child = e.layoutAs(n, as, 0, 0, slotW, cbH)
		}
		if child != nil {
			w := child.Margin[3] + child.W + child.Margin[1]
			h := child.Margin[0] + child.H + child.Margin[2]
			up, down := h, 0.0
			if base, ok := baseline(child, st); ok && !framedPicture {
				up = child.Margin[0] + base
				down = h - up
			}
			*out = append(*out, atom{kind: atomBox, box: child, st: st, w: w, h: h, node: n, wrap: e.wraps(n), upright: e.standingBox(n, st, up, down)})
		}
		return
	}
	padL, _ := css.Resolve(st.Padding[3], st.FontSize, side)
	marL, _ := css.Resolve(st.Margin[3], st.FontSize, side)
	padR, _ := css.Resolve(st.Padding[1], st.FontSize, side)
	marR, _ := css.Resolve(st.Margin[1], st.FontSize, side)
	frame := [2]float64{st.BorderWidth[3], st.BorderWidth[1]}
	if st.Display == "contents" { // it has no box
		padL, marL, padR, marR, frame = 0, 0, 0, 0, [2]float64{}
	}
	// The margin is around the element, so it belongs to the parent's box.
	gap := func(w float64, n *dom.Node, clone int8) {
		if w == 0 && clone == 0 {
			return
		}
		face := e.styleFace(st)
		a := atom{kind: atomGap, st: st, face: face, advance: w, node: n, clone: clone}
		if clone > 0 {
			a.tail = padR + frame[1]
		}
		if !forMeasure && !e.quirks {
			a.upright = e.standing(n)
		}
		*out = append(*out, a)
	}
	first := len(*out)
	clone := int8(0)
	if st.Cloned && padL+padR+frame[0]+frame[1] > 0 {
		clone = 1
	}
	gap(marL, parent(n), 0)
	margin := len(*out)
	gap(padL+frame[0], n, clone)
	before := len(*out)
	inside := e.inside
	if holdsAbsolute(st) {
		e.inside = n
	}
	var parts []*dom.Node // of a table that isn't there
	for _, c := range e.composedChildren(n) {
		if e.isTablePart(c) && !outOfFlow(e.style(c)) {
			parts = append(parts, c)
			continue
		}
		if len(parts) > 0 {
			if c.Type == dom.TypeText && strings.TrimSpace(c.Text) == "" {
				continue
			}
			e.collectOne(e.anonymous(n, parts, "inline-table"), cbW, cbH, forMeasure, out)
			parts = nil
		}
		e.collectOne(c, cbW, cbH, forMeasure, out)
	}
	if len(parts) > 0 {
		e.collectOne(e.anonymous(n, parts, "inline-table"), cbW, cbH, forMeasure, out)
	}
	e.inside = inside
	ends := len(*out)
	gap(padR+frame[1], n, -clone)
	if st.Display != "contents" && before == margin && !forMeasure && hollow((*out)[before:]) { // it has a place, though there is nothing in it
		a := atom{kind: atomGap, st: st, face: e.styleFace(st), node: n}
		if !e.quirks {
			a.upright = e.standing(n)
		}
		*out = append(*out, a)
	}
	gap(marR, parent(n), 0)
	for i := ends; ends > before && i < len(*out); i++ {
		(*out)[i].shuts = true
	}
	if (st.WhiteSpace == "nowrap" || st.WhiteSpace == "pre") && e.wraps(n) { // lines may break around it
		if a := firstThing((*out)[before:]); a != nil {
			a.opens = true
		}
		if a := lastThing((*out)[before:]); a != nil {
			a.closes = true
		}
	}
	if d := relativeOffset(st, cbW, cbH); d != [2]float64{} && !forMeasure {
		for i := first; i < len(*out); i++ {
			a := &(*out)[i]
			a.moved[0], a.moved[1] = a.moved[0]+d[0], a.moved[1]+d[1]
		}
	}
}

var materialIconMap = map[string]string{
	"arrow_drop_down": "v",
	"arrow_drop_up":   "^",
	"expand_more":     "v",
	"expand_less":     "^",
	"chevron_right":   "›",
	"chevron_left":    "‹",
	"navigate_next":   "›",
	"navigate_before": "‹",
	"arrow_forward":   "→",
	"arrow_back":      "←",
	"close":           "×",
	"clear":           "×",
	"check":           "✓",
	"done":            "✓",
	"search":          "Q",
	"menu":            "≡",
	"more_vert":       ":",
	"more_horiz":      "…",
	"open_in_new":     "↗",
	"launch":          "↗",
	"content_copy":    "[]",
	"info":            "i",
	"info_outline":    "i",
	"help":            "?",
	"help_outline":    "?",
	"warning":         "!",
	"error":           "×",
	"star":            "*",
	"star_border":     "*",
	"favorite":        "♥",
	"home":            "H",
	"settings":        "*",
	"add":             "+",
	"remove":          "−",
	"edit":            "/",
	"delete":          "×",
	"link":            "#",
	"code":            "</>",
}

func materialIconGlyph(name string) (string, bool) {
	g, ok := materialIconMap[strings.ToLower(name)]
	return g, ok
}

// growsWithContent reports whether a box may be higher than its set height.
func growsWithContent(st *css.Style) bool {
	return strings.HasPrefix(st.Display, "table") && st.Display != "table-caption" || st.Display == "inline-table" ||
		st.Height.Unit == css.UnitAuto && st.AspectRatio > 0 && !scrolls(st)
}

// hollow reports whether there is nothing among atoms that says where the
// element around them is.
func hollow(atoms []atom) bool {
	for i := range atoms {
		if k := atoms[i].kind; k != atomSpace && k != atomFloat && k != atomChance {
			return false
		}
	}
	return true
}

// partOfRoom reports whether the padding or a limit of the width is a part of
// the room.
func partOfRoom(st *css.Style) bool {
	return st.Padding[1].OfRoom() || st.Padding[3].OfRoom() || st.Margin[1].OfRoom() || st.Margin[3].OfRoom() || st.MinWidth.OfRoom() || st.MaxWidth.OfRoom()
}

// pictureLimits keeps the size of a picture on a line in the least and the
// greatest one it may have. What isn't set follows in its shape (CSS 2, 10.4).
func pictureLimits(st *css.Style, w, h, cbW, cbH float64, given func(css.Length) bool) (float64, float64) {
	limit := func(l css.Length, of, none float64) float64 {
		if l.Unit == css.UnitAuto || l.OfRoom() && of < 0 {
			return none
		}
		if v, ok := css.Resolve(l, st.FontSize, of); ok && v >= 0 {
			return v
		}
		return none
	}
	minW, maxW := 0.0, math.Inf(1)
	if given(st.MinWidth) {
		minW = limit(st.MinWidth, cbW, minW)
	}
	if given(st.MaxWidth) {
		maxW = limit(st.MaxWidth, cbW, maxW)
	}
	minH, maxH := limit(st.MinHeight, cbH, 0), limit(st.MaxHeight, cbH, math.Inf(1))
	maxW, maxH = max(maxW, minW), max(maxH, minH)
	autoW, autoH := !given(st.Width), st.Height.Unit == css.UnitAuto
	fitW := func(v float64) float64 { return min(max(v, minW), maxW) }
	fitH := func(v float64) float64 { return min(max(v, minH), maxH) }
	if w <= 0 || h <= 0 || !autoW && !autoH {
		return fitW(w), fitH(h)
	}
	shape := h / w
	switch {
	case !autoW:
		w = fitW(w)
		return w, fitH(w * shape)
	case !autoH:
		h = fitH(h)
		return fitW(h / shape), h
	}
	wide, high, small, low := w > maxW, h > maxH, w < minW, h < minH
	switch {
	case wide && high && maxW/w > maxH/h:
		return max(minW, maxH/shape), maxH
	case wide && !low:
		return maxW, max(maxW*shape, minH)
	case small && low && minW/w <= minH/h:
		return min(maxW, minH/shape), minH
	case small && !high:
		return minW, min(minW*shape, maxH)
	case high && !small:
		return max(maxH/shape, minW), maxH
	case low && !wide:
		return min(minH/shape, maxW), minH
	}
	return fitW(w), fitH(h)
}
