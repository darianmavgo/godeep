package engine

import (
	"bytes"
	"image"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

type boxKind uint8

const (
	bBlock    boxKind = iota // block container (block, list-item, inline-block, flow-root, cell, caption)
	bInline                  // non-replaced inline box
	bText                    // a run of text (inline-level)
	bReplaced                // replaced element (image)
	bBreak                   // <br>
	bTable
	bRowGroup
	bRow
	bCell
	bCaption
	bColGroup
	bCol
)

// box is a node of the box tree; layout fills in its geometry.
type box struct {
	kind        boxKind
	style       *Style
	node        *html.Node // element, or nil for anonymous boxes and text
	parent      *box
	children    []*box
	text        string
	pseudo      string
	inlineLevel bool // outer display type is inline
	anon        bool

	img            image.Image
	intrW, intrH   float64
	hasIW, hasIH   bool
	marker         *box // list-item marker (outside markers are placed by line layout)
	markerOutside  bool
	colspan, rowsp int
	// split inline parts (block-in-inline): first/last part flags for edges.
	noLeftEdge, noRightEdge bool

	// --- layout results (absolute coordinates, content box) ---
	x, y, w, h float64
	m, bd, p   [4]float64
	lines      []*line
	baseline   float64 // absolute y of the baseline used for vertical-align
	hasBase    bool
	firstBase  float64
	hasFirst   bool
	staticX    float64
	staticY    float64
	frags      []*fragment // inline boxes: one fragment per line
	laidOut    bool
	relDX      float64
	relDY      float64
	clip       rectF // clip rect in absolute coordinates (inherited by descendants)
	hasClip    bool
	tbl        *tableLayout
	colIndex   int
	rowIndex   int
	collapsedB [4]borderEdge // collapsed borders for cells
}

type rectF struct{ x0, y0, x1, y1 float64 }

func (b *box) isPositioned() bool {
	return b.style.Position != "static" && b.style.Position != "sticky"
}

func (b *box) isAbs() bool { return b.style.Position == "absolute" || b.style.Position == "fixed" }

func (b *box) isFloat() bool { return b.style.Float != "none" && !b.isAbs() }

// inFlow reports whether b takes part in normal flow.
func (b *box) inFlow() bool { return !b.isAbs() && !b.isFloat() }

func (b *box) blockLevel() bool {
	switch b.kind {
	case bText, bBreak, bInline:
		return false
	}
	return !b.inlineLevel
}

// borderBox returns the border box in absolute coordinates.
func (b *box) borderBox() rectF {
	return rectF{b.x - b.p[3] - b.bd[3], b.y - b.p[0] - b.bd[0], b.x + b.w + b.p[1] + b.bd[1], b.y + b.h + b.p[2] + b.bd[2]}
}

func (b *box) paddingBox() rectF {
	return rectF{b.x - b.p[3], b.y - b.p[0], b.x + b.w + b.p[1], b.y + b.h + b.p[2]}
}

func (b *box) marginBox() rectF {
	r := b.borderBox()
	return rectF{r.x0 - b.m[3], r.y0 - b.m[0], r.x1 + b.m[1], r.y1 + b.m[2]}
}

// --- box generation ---

type builder struct {
	d        *Document
	counters map[string][]int // counter name -> stack of values
	quoteDep int
	scopes   [][]string // per element nesting: counter names created at this level
}

// styleOf computes (and caches) the style of element n.
func (d *Document) styleOf(n *html.Node, parent *Style) *Style {
	if s, ok := d.styles[n]; ok {
		return s
	}
	isRoot := n.Parent != nil && n.Parent.Type == html.DocumentNode
	s := computeStyle(d.cascade(n, ""), parent, &d.env, isRoot)
	if isRoot {
		d.env.rootSize = s.FontSize
	}
	d.styles[n] = s
	return s
}

// buildBoxes generates the box tree for the document's root element.
func (d *Document) buildBoxes() *box {
	var rootEl *html.Node
	for c := d.Root.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			rootEl = c
			break
		}
	}
	if rootEl == nil {
		return nil
	}
	bl := &builder{d: d, counters: map[string][]int{}}
	bl.scopes = append(bl.scopes, nil)
	boxes := bl.element(rootEl, nil)
	bl.popScope()
	if len(boxes) == 0 {
		return nil
	}
	root := boxes[0]
	if root.inlineLevel || root.kind != bBlock && root.kind != bTable {
		// The root is always block-level.
		root.inlineLevel = false
	}
	fixTree(root)
	return root
}

func (bl *builder) pushScope() { bl.scopes = append(bl.scopes, nil) }

func (bl *builder) popScope() {
	top := bl.scopes[len(bl.scopes)-1]
	for _, name := range top {
		st := bl.counters[name]
		if len(st) > 0 {
			bl.counters[name] = st[:len(st)-1]
		}
	}
	bl.scopes = bl.scopes[:len(bl.scopes)-1]
}

func (bl *builder) resetCounter(name string, v int) {
	bl.counters[name] = append(bl.counters[name], v)
	// Scope: this element and its following siblings, so register with the
	// parent's scope level (the one below the element's own).
	i := len(bl.scopes) - 2
	if i < 0 {
		i = 0
	}
	bl.scopes[i] = append(bl.scopes[i], name)
}

func (bl *builder) incCounter(name string, v int) {
	st := bl.counters[name]
	if len(st) == 0 {
		bl.resetCounter(name, 0)
		st = bl.counters[name]
	}
	st[len(st)-1] += v
}

func (bl *builder) applyCounters(s *Style, n *html.Node, listItem bool) {
	for _, c := range s.CounterReset {
		bl.resetCounter(c.name, c.val)
	}
	if n != nil && n.Namespace == "" {
		switch strings.ToLower(n.Data) {
		case "ol", "ul", "menu", "dir":
			hasReset := false
			for _, c := range s.CounterReset {
				if c.name == "list-item" {
					hasReset = true
				}
			}
			if !hasReset {
				start := 0
				if v, ok := attr(n, "start"); ok && strings.EqualFold(n.Data, "ol") {
					if x, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
						start = x - 1
					}
				}
				if hasAttr(n, "reversed") {
					// Not supported: count up.
				}
				bl.resetCounter("list-item", start)
			}
		}
	}
	explicitListItem := false
	for _, c := range s.CounterInc {
		if c.name == "list-item" {
			explicitListItem = true
		}
		bl.incCounter(c.name, c.val)
	}
	if listItem && !explicitListItem {
		if n != nil {
			if v, ok := attr(n, "value"); ok && strings.EqualFold(n.Data, "li") {
				if x, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
					st := bl.counters["list-item"]
					if len(st) == 0 {
						bl.resetCounter("list-item", 0)
						st = bl.counters["list-item"]
					}
					st[len(st)-1] = x
					return
				}
			}
		}
		bl.incCounter("list-item", 1)
	}
}

func (bl *builder) counterValue(name string) int {
	st := bl.counters[name]
	if len(st) == 0 {
		return 0
	}
	return st[len(st)-1]
}

// element generates the boxes for element n (normally one, none for
// display:none, several for display:contents).
func (bl *builder) element(n *html.Node, parent *Style) []*box {
	d := bl.d
	if err := d.ctx.Err(); err != nil {
		return nil
	}
	s := d.styleOf(n, parent)
	if s.Display == "none" {
		return nil
	}
	tag := ""
	if n.Namespace == "" {
		tag = strings.ToLower(n.Data)
	}
	switch tag {
	case "head", "script", "style", "title", "meta", "link", "template", "noscript", "base":
		if s.Display == "none" || tag != "head" && tag != "noscript" {
			return nil
		}
	}
	bl.pushScope()
	defer bl.popScope()
	bl.applyCounters(s, n, s.Display == "list-item")

	if tag == "br" {
		return []*box{{kind: bBreak, style: s, node: n, inlineLevel: true}}
	}
	if s.Display == "contents" {
		var out []*box
		out = append(out, bl.pseudo(n, s, "before")...)
		out = append(out, bl.childrenOf(n, s)...)
		out = append(out, bl.pseudo(n, s, "after")...)
		return out
	}
	b := &box{style: s, node: n}
	setDisplay(b, s.Display)

	// Replaced elements.
	if rb := bl.replaced(n, tag, s); rb != nil {
		rb.inlineLevel = !blockOuter(s.Display)
		return []*box{rb}
	}
	if n.Namespace != "" && n.Namespace != "http://www.w3.org/1999/xhtml" && n.Namespace != "html" {
		// Foreign content (SVG, MathML): not rendered.
		if n.Namespace == "svg" || strings.Contains(n.Namespace, "svg") {
			return nil
		}
	}

	var kids []*box
	kids = append(kids, bl.pseudo(n, s, "before")...)
	if tag == "input" || tag == "button" || tag == "textarea" || tag == "select" {
		kids = append(kids, bl.formControl(n, tag, s)...)
	}
	if tag != "input" && tag != "textarea" && tag != "select" {
		kids = append(kids, bl.childrenOf(n, s)...)
	}
	kids = append(kids, bl.pseudo(n, s, "after")...)
	for _, k := range kids {
		k.parent = b
	}
	b.children = kids
	if s.Display == "list-item" {
		bl.addMarker(b)
	}
	if b.kind == bCell || b.kind == bCol || b.kind == bColGroup {
		b.colspan, b.rowsp = 1, 1
		if v, ok := attr(n, "colspan"); ok && b.kind == bCell {
			if x, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && x > 0 {
				b.colspan = min(x, 1000)
			}
		}
		if v, ok := attr(n, "span"); ok && b.kind != bCell {
			if x, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && x > 0 {
				b.colspan = min(x, 1000)
			}
		}
		if v, ok := attr(n, "rowspan"); ok && b.kind == bCell {
			if x, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && x >= 0 {
				b.rowsp = min(x, 65534)
				if x == 0 {
					b.rowsp = 65534
				}
			}
		}
	}
	return []*box{b}
}

func blockOuter(display string) bool {
	switch display {
	case "inline", "inline-block", "inline-table", "inline-flex", "inline-grid":
		return false
	}
	return true
}

func setDisplay(b *box, display string) {
	switch display {
	case "inline":
		b.kind, b.inlineLevel = bInline, true
	case "inline-block", "inline-flex", "inline-grid":
		b.kind, b.inlineLevel = bBlock, true
	case "table":
		b.kind = bTable
	case "inline-table":
		b.kind, b.inlineLevel = bTable, true
	case "table-row-group", "table-header-group", "table-footer-group":
		b.kind = bRowGroup
	case "table-row":
		b.kind = bRow
	case "table-cell":
		b.kind = bCell
		b.colspan, b.rowsp = 1, 1
	case "table-caption":
		b.kind = bCaption
	case "table-column-group":
		b.kind = bColGroup
		b.colspan = 1
	case "table-column":
		b.kind = bCol
		b.colspan = 1
	default: // block, list-item, flow-root, flex, grid, run-in
		b.kind = bBlock
	}
}

func (bl *builder) childrenOf(n *html.Node, s *Style) []*box {
	var out []*box
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch c.Type {
		case html.TextNode:
			if c.Data == "" {
				continue
			}
			t := c.Data
			if strings.EqualFold(n.Data, "pre") && c == n.FirstChild && strings.HasPrefix(t, "\n") && bl.d.XML {
				// The HTML parser drops a leading newline in <pre>; do the same for XHTML.
			}
			out = append(out, &box{kind: bText, style: textStyle(s), text: t, inlineLevel: true})
		case html.ElementNode:
			out = append(out, bl.element(c, s)...)
		}
	}
	return out
}

// textStyle returns the style for anonymous text: inherited properties only.
func textStyle(parent *Style) *Style {
	s := inheritFrom(parent)
	s.Display = "inline"
	return s
}

// pseudo generates ::before / ::after boxes.
func (bl *builder) pseudo(n *html.Node, parent *Style, which string) []*box {
	decl := bl.d.cascade(n, which)
	if decl == nil {
		return nil
	}
	s := computeStyle(decl, parent, &bl.d.env, false)
	items, ok := s.Content.([]contentItem)
	if !ok || s.Display == "none" {
		return nil
	}
	bl.pushScope()
	defer bl.popScope()
	bl.applyCounters(s, nil, s.Display == "list-item")
	b := &box{style: s, pseudo: which}
	setDisplay(b, s.Display)
	ts := textStyle(s)
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			b.children = append(b.children, &box{kind: bText, style: ts, text: text.String(), inlineLevel: true, parent: b})
			text.Reset()
		}
	}
	for _, it := range items {
		switch it.kind {
		case "string":
			text.WriteString(it.str)
		case "attr":
			v, _ := attr(n, it.str)
			text.WriteString(v)
		case "counter":
			text.WriteString(formatCounter(bl.counterValue(it.str), it.sty))
		case "counters":
			st := bl.counters[it.str]
			if len(st) == 0 {
				st = []int{0}
			}
			for i, v := range st {
				if i > 0 {
					text.WriteString(it.sep)
				}
				text.WriteString(formatCounter(v, it.sty))
			}
		case "open-quote", "close-quote", "no-open-quote", "no-close-quote":
			text.WriteString(bl.quote(s, it.kind))
		case "url":
			flush()
			if img := bl.d.image(it.str); img != nil {
				r := &box{kind: bReplaced, style: textStyle(s), img: img, inlineLevel: true, parent: b}
				r.intrW, r.intrH = float64(img.Bounds().Dx()), float64(img.Bounds().Dy())
				r.hasIW, r.hasIH = true, true
				b.children = append(b.children, r)
			}
		}
	}
	flush()
	if s.Display == "list-item" {
		bl.addMarker(b)
	}
	return []*box{b}
}

func (bl *builder) quote(s *Style, kind string) string {
	q := s.Quotes
	if q == nil && !s.QuotesNone {
		q = quotePairs{{"“", "”"}, {"‘", "’"}}
	}
	switch kind {
	case "open-quote":
		d := bl.quoteDep
		bl.quoteDep++
		if len(q) == 0 {
			return ""
		}
		return q[min(d, len(q)-1)][0]
	case "close-quote":
		if bl.quoteDep == 0 {
			return ""
		}
		bl.quoteDep--
		if len(q) == 0 {
			return ""
		}
		return q[min(bl.quoteDep, len(q)-1)][1]
	case "no-open-quote":
		bl.quoteDep++
	case "no-close-quote":
		if bl.quoteDep > 0 {
			bl.quoteDep--
		}
	}
	return ""
}

func (bl *builder) addMarker(b *box) {
	s := b.style
	ms := textStyle(s)
	ms.TextIndent = Len{}
	var mk *box
	if s.ListImage != "" {
		if img := bl.d.image(s.ListImage); img != nil {
			mk = &box{kind: bReplaced, style: ms, img: img, inlineLevel: true, parent: b}
			mk.intrW, mk.intrH = float64(img.Bounds().Dx()), float64(img.Bounds().Dy())
			mk.hasIW, mk.hasIH = true, true
		}
	}
	if mk == nil {
		var t string
		switch s.ListType {
		case "none":
			return
		case "disc":
			t = "•"
		case "circle":
			t = "◦"
		case "square":
			t = "▪"
		default:
			t = formatCounter(bl.counterValue("list-item"), s.ListType) + "."
		}
		mk = &box{kind: bText, style: ms, text: t, inlineLevel: true, parent: b}
		if s.ListType == "disc" || s.ListType == "circle" || s.ListType == "square" {
			mk.pseudo = "marker-" + s.ListType
		} else {
			mk.pseudo = "marker"
		}
	}
	if s.ListPos == "inside" {
		// Inside markers are ordinary inline content; add a space after
		// text markers.
		if mk.kind == bText {
			mk.text += " "
			if mk.pseudo != "marker" {
				mk.text = mk.text[:len(mk.text)-1]
				mk.pseudo += "-inside"
			}
		}
		b.children = append([]*box{mk}, b.children...)
		return
	}
	b.marker = mk
	b.markerOutside = true
}

func formatCounter(v int, style string) string {
	switch style {
	case "none":
		return ""
	case "disc":
		return "•"
	case "circle":
		return "◦"
	case "square":
		return "▪"
	case "decimal-leading-zero":
		if v >= 0 && v < 10 {
			return "0" + strconv.Itoa(v)
		}
		return strconv.Itoa(v)
	case "lower-roman", "upper-roman":
		if v <= 0 || v >= 4000 {
			return strconv.Itoa(v)
		}
		r := roman(v)
		if style == "upper-roman" {
			r = strings.ToUpper(r)
		}
		return r
	case "lower-alpha", "lower-latin", "upper-alpha", "upper-latin":
		if v <= 0 {
			return strconv.Itoa(v)
		}
		s := alpha(v)
		if strings.HasPrefix(style, "upper") {
			s = strings.ToUpper(s)
		}
		return s
	case "lower-greek":
		if v <= 0 {
			return strconv.Itoa(v)
		}
		letters := []rune("αβγδεζηθικλμνξοπρστυφχψω")
		var out []rune
		for v > 0 {
			v--
			out = append([]rune{letters[v%len(letters)]}, out...)
			v /= len(letters)
		}
		return string(out)
	case "armenian", "georgian":
		return strconv.Itoa(v)
	}
	return strconv.Itoa(v)
}

func roman(v int) string {
	vals := []int{1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1}
	syms := []string{"m", "cm", "d", "cd", "c", "xc", "l", "xl", "x", "ix", "v", "iv", "i"}
	var b strings.Builder
	for i, x := range vals {
		for v >= x {
			b.WriteString(syms[i])
			v -= x
		}
	}
	return b.String()
}

func alpha(v int) string {
	var out []byte
	for v > 0 {
		v--
		out = append([]byte{byte('a' + v%26)}, out...)
		v /= 26
	}
	return string(out)
}

// replaced returns a replaced box for images (and <object> with image data).
func (bl *builder) replaced(n *html.Node, tag string, s *Style) *box {
	var src string
	switch tag {
	case "img":
		src, _ = attr(n, "src")
	case "object":
		src, _ = attr(n, "data")
	case "embed":
		src, _ = attr(n, "src")
	case "input":
		if t, _ := attr(n, "type"); strings.EqualFold(t, "image") {
			src, _ = attr(n, "src")
		} else {
			return nil
		}
	default:
		return nil
	}
	b := &box{kind: bReplaced, style: s, node: n}
	if src != "" {
		if img := bl.d.image(resolveURL(bl.d.URL, src)); img != nil {
			b.img = img
			b.intrW, b.intrH = float64(img.Bounds().Dx()), float64(img.Bounds().Dy())
			b.hasIW, b.hasIH = true, true
			return b
		}
	}
	if tag == "object" {
		return nil // render fallback content
	}
	// Broken image: show alt text inline, else an empty box.
	if alt, ok := attr(n, "alt"); ok && alt != "" && tag == "img" {
		if s.Width.Auto && s.Height.Auto {
			ib := &box{kind: bInline, style: s, node: n, inlineLevel: true}
			ib.children = []*box{{kind: bText, style: textStyle(s), text: alt, inlineLevel: true, parent: ib}}
			return ib
		}
	}
	return b
}

func (bl *builder) formControl(n *html.Node, tag string, s *Style) []*box {
	var t string
	switch tag {
	case "input":
		typ, _ := attr(n, "type")
		switch strings.ToLower(typ) {
		case "hidden":
			return nil
		case "submit":
			t = "Submit"
		case "reset":
			t = "Reset"
		case "checkbox", "radio":
			return nil
		}
		if v, ok := attr(n, "value"); ok {
			t = v
		}
	case "textarea":
		t = textContent(n)
	case "select":
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && strings.EqualFold(c.Data, "option") {
				t = strings.TrimSpace(textContent(c))
				break
			}
		}
	}
	if t == "" {
		return nil
	}
	return []*box{{kind: bText, style: textStyle(s), text: t, inlineLevel: true}}
}

// --- tree fix-up: anonymous boxes ---

// fixTree establishes the box tree invariants: block containers hold
// either only block-level or only inline-level children, and table parts
// are properly nested.
func fixTree(b *box) {
	for _, c := range b.children {
		c.parent = b
		fixTree(c)
	}
	switch b.kind {
	case bTable:
		fixTable(b)
	case bRowGroup:
		b.children = wrapRun(b, b.children, func(c *box) bool { return c.kind == bRow }, bRow)
	case bRow:
		b.children = wrapRun(b, b.children, func(c *box) bool { return c.kind == bCell }, bCell)
	}
	if b.kind == bBlock || b.kind == bCell || b.kind == bCaption || b.kind == bInline {
		b.children = wrapStrayTableParts(b, b.children)
	}
	if b.kind == bInline {
		return
	}
	if b.kind == bBlock || b.kind == bCell || b.kind == bCaption {
		fixBlockContainer(b)
	}
}

// fixBlockContainer wraps inline runs in anonymous blocks when b has
// block-level children, splitting inlines that contain blocks.
func fixBlockContainer(b *box) {
	hasBlock := false
	for _, c := range b.children {
		if c.blockLevel() && c.inFlow() || containsBlock(c) {
			hasBlock = true
			break
		}
	}
	if !hasBlock {
		return
	}
	// Split inlines containing blocks.
	var flat []*box
	for _, c := range b.children {
		if c.kind == bInline && containsBlock(c) {
			flat = append(flat, splitInline(c)...)
		} else {
			flat = append(flat, c)
		}
	}
	var out []*box
	var run []*box
	flushRun := func() {
		if len(run) == 0 {
			return
		}
		// Runs that are only collapsible whitespace (and out-of-flow boxes)
		// produce no anonymous block.
		if allWhitespace(run) {
			for _, r := range run {
				if r.kind != bText {
					out = append(out, r)
				}
			}
			run = nil
			return
		}
		ab := &box{kind: bBlock, style: anonBlockStyle(b.style), anon: true, parent: b}
		for _, r := range run {
			r.parent = ab
		}
		ab.children = run
		out = append(out, ab)
		run = nil
	}
	for _, c := range flat {
		if c.blockLevel() && c.inFlow() {
			flushRun()
			c.parent = b
			out = append(out, c)
		} else {
			run = append(run, c)
		}
	}
	flushRun()
	b.children = out
}

func anonBlockStyle(p *Style) *Style {
	s := inheritFrom(p)
	s.Display = "block"
	return s
}

func allWhitespace(run []*box) bool {
	for _, r := range run {
		switch r.kind {
		case bText:
			if r.style.WhiteSpace == "pre" || r.style.WhiteSpace == "pre-wrap" || r.style.WhiteSpace == "break-spaces" {
				if r.text != "" {
					return false
				}
			}
			if strings.Trim(r.text, " \t\n\r\f") != "" {
				return false
			}
			if r.style.WhiteSpace == "pre-line" && strings.Contains(r.text, "\n") {
				return false
			}
		default:
			if r.inFlow() {
				return false
			}
		}
	}
	return true
}

func containsBlock(b *box) bool {
	if b.kind != bInline {
		return false
	}
	for _, c := range b.children {
		if c.blockLevel() && c.inFlow() || containsBlock(c) {
			return true
		}
	}
	return false
}

// splitInline splits an inline box containing block-level boxes into
// inline parts and the blocks (CSS2.1 §9.2.1.1). Blocks keep their place;
// the inline parts get copies of the inline's style.
func splitInline(b *box) []*box {
	var out []*box
	cur := &box{kind: bInline, style: b.style, node: b.node, inlineLevel: true, pseudo: b.pseudo, noRightEdge: true}
	parts := []*box{cur}
	for _, c := range b.children {
		var pieces []*box
		if c.kind == bInline && containsBlock(c) {
			pieces = splitInline(c)
		} else {
			pieces = []*box{c}
		}
		for _, p := range pieces {
			if p.blockLevel() && p.inFlow() {
				out = append(out, cur)
				out = append(out, p)
				cur = &box{kind: bInline, style: b.style, node: b.node, inlineLevel: true, pseudo: b.pseudo, noLeftEdge: true, noRightEdge: true}
				parts = append(parts, cur)
				continue
			}
			p.parent = cur
			cur.children = append(cur.children, p)
		}
	}
	cur.noRightEdge = false
	out = append(out, cur)
	_ = parts
	return out
}

func isTablePart(k boxKind) bool {
	switch k {
	case bRowGroup, bRow, bCell, bCaption, bColGroup, bCol:
		return true
	}
	return false
}

// wrapRun wraps consecutive children that fail ok in an anonymous box of
// kind k (dropping whitespace-only text between table parts).
func wrapRun(parent *box, kids []*box, ok func(*box) bool, k boxKind) []*box {
	var out, run []*box
	flush := func() {
		if len(run) == 0 {
			return
		}
		if allWhitespace(run) && allText(run) {
			run = nil
			return
		}
		ab := &box{kind: k, style: anonTableStyle(parent.style, k), anon: true, parent: parent}
		if k == bCell {
			ab.colspan, ab.rowsp = 1, 1
		}
		for _, r := range run {
			r.parent = ab
		}
		ab.children = run
		fixTree(ab)
		out = append(out, ab)
		run = nil
	}
	for _, c := range kids {
		if ok(c) {
			flush()
			out = append(out, c)
		} else {
			run = append(run, c)
		}
	}
	flush()
	return out
}

func allText(run []*box) bool {
	for _, r := range run {
		if r.kind != bText {
			return false
		}
	}
	return true
}

func anonTableStyle(p *Style, k boxKind) *Style {
	s := inheritFrom(p)
	switch k {
	case bRowGroup:
		s.Display = "table-row-group"
	case bRow:
		s.Display = "table-row"
	case bCell:
		s.Display = "table-cell"
	case bTable:
		s.Display = "table"
	}
	return s
}

func fixTable(t *box) {
	// Children of a table: captions, column groups, row groups, rows.
	t.children = wrapRun(t, t.children, func(c *box) bool {
		switch c.kind {
		case bRowGroup, bRow, bCaption, bColGroup, bCol:
			return true
		}
		return !c.inFlow() && c.kind != bText
	}, bRow)
	// Rows directly in the table go into anonymous row groups.
	var out, run []*box
	flush := func() {
		if len(run) == 0 {
			return
		}
		g := &box{kind: bRowGroup, style: anonTableStyle(t.style, bRowGroup), anon: true, parent: t}
		for _, r := range run {
			r.parent = g
		}
		g.children = run
		out = append(out, g)
		run = nil
	}
	for _, c := range t.children {
		if c.kind == bRow {
			run = append(run, c)
			continue
		}
		flush()
		out = append(out, c)
	}
	flush()
	t.children = out
}

// wrapStrayTableParts wraps table parts that are not inside a table in an
// anonymous table.
func wrapStrayTableParts(parent *box, kids []*box) []*box {
	var out, run []*box
	flush := func() {
		if len(run) == 0 {
			return
		}
		// Trim trailing whitespace text.
		tb := &box{kind: bTable, style: anonTableStyle(parent.style, bTable), anon: true, parent: parent}
		if parent.kind == bInline {
			tb.inlineLevel = true
			tb.style.Display = "inline-table"
		}
		var keep []*box
		for _, r := range run {
			if r.kind == bText && strings.Trim(r.text, " \t\n\r\f") == "" {
				continue
			}
			r.parent = tb
			keep = append(keep, r)
		}
		tb.children = keep
		fixTree(tb)
		out = append(out, tb)
		run = nil
	}
	for i, c := range kids {
		if isTablePart(c.kind) {
			run = append(run, c)
			continue
		}
		if len(run) > 0 && c.kind == bText && strings.Trim(c.text, " \t\n\r\f") == "" {
			// Whitespace between table parts: keep in the run only if more
			// parts follow.
			more := false
			for _, n := range kids[i+1:] {
				if isTablePart(n.kind) {
					more = true
					break
				}
				if !(n.kind == bText && strings.Trim(n.text, " \t\n\r\f") == "") {
					break
				}
			}
			if more {
				run = append(run, c)
				continue
			}
		}
		flush()
		out = append(out, c)
	}
	flush()
	return out
}

var _ = bytes.MinRead
