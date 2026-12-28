package devtools

import (
	"cmp"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/forms"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/layout"
)

// The domain DOMSnapshot: all of the documents at once, with what is laid out and its styles,
// as Blink's InspectorDOMSnapshotAgent has it. The panel "CSS overview" is made of it.

func init() { Register("DOMSnapshot", newSnapshots) }

func newSnapshots(s *Session) Part {
	on := false
	return Part{Commands: Commands{
		"enable": func(*Call) (any, error) { on = true; return nil, nil },
		"disable": func(*Call) (any, error) {
			if !on {
				return nil, &Error{Code: -32000, Message: "DOM snapshot agent hasn't been enabled."}
			}
			on = false
			return nil, nil
		},
		"captureSnapshot": func(c *Call) (any, error) { return capture(s, c) },
	}}
}

// rare are the values of the few nodes that have one.
type rare[T any] struct {
	Index []int `json:"index"`
	Value []T   `json:"value"`
}

func (r *rare[T]) set(i int, v T) { r.Index, r.Value = append(r.Index, i), append(r.Value, v) }

// flags are the nodes that something is true of.
type flags struct {
	Index []int `json:"index"`
}

type rect = []float64

type nodeTree struct {
	Parent    []int      `json:"parentIndex"`
	Type      []int      `json:"nodeType"`
	Shadow    *rare[int] `json:"shadowRootType"`
	Name      []int      `json:"nodeName"`
	Value     []int      `json:"nodeValue"`
	Backend   []int      `json:"backendNodeId"`
	Attrs     [][]int    `json:"attributes"`
	Text      *rare[int] `json:"textValue"`
	Input     *rare[int] `json:"inputValue"`
	Checked   *flags     `json:"inputChecked"`
	Selected  *flags     `json:"optionSelected"`
	Document  *rare[int] `json:"contentDocumentIndex"`
	Pseudo    *rare[int] `json:"pseudoType"`
	PseudoID  *rare[int] `json:"pseudoIdentifier"`
	Clickable *flags     `json:"isClickable"`
	Source    *rare[int] `json:"currentSourceURL"`
	Origin    *rare[int] `json:"originURL"`
}

type layoutTree struct {
	Node     []int     `json:"nodeIndex"`
	Styles   [][]int   `json:"styles"`
	Bounds   []rect    `json:"bounds"`
	Text     []int     `json:"text"`
	Stacking *flags    `json:"stackingContexts"`
	Order    []int     `json:"paintOrders,omitempty"`
	Offset   []rect    `json:"offsetRects,omitempty"`
	Scroll   []rect    `json:"scrollRects,omitempty"`
	Client   []rect    `json:"clientRects,omitempty"`
	Behind   []int     `json:"blendedBackgroundColors,omitempty"`
	Opacity  []float64 `json:"textColorOpacities,omitempty"`
}

type textBoxes struct {
	Layout []int  `json:"layoutIndex"`
	Bounds []rect `json:"bounds"`
	Start  []int  `json:"start"`
	Length []int  `json:"length"`
}

type documentShot struct {
	URL      int         `json:"documentURL"`
	Title    int         `json:"title"`
	Base     int         `json:"baseURL"`
	Language int         `json:"contentLanguage"`
	Encoding int         `json:"encodingName"`
	Public   int         `json:"publicId"`
	System   int         `json:"systemId"`
	Frame    int         `json:"frameId"`
	Nodes    *nodeTree   `json:"nodes"`
	Layout   *layoutTree `json:"layout"`
	Boxes    *textBoxes  `json:"textBoxes"`
	X        float64     `json:"scrollOffsetX"`
	Y        float64     `json:"scrollOffsetY"`
	W        float64     `json:"contentWidth"`
	H        float64     `json:"contentHeight"`
}

type snapshotWish struct {
	Styles  []string `json:"computedStyles"`
	Order   bool     `json:"includePaintOrder"`
	Rects   bool     `json:"includeDOMRects"`
	Behind  bool     `json:"includeBlendedBackgroundColors"`
	Opacity bool     `json:"includeTextColorOpacities"`
}

// shooter makes the snapshot of one document after the other.
type shooter struct {
	snapshotWish
	t       *Nodes
	strings []string
	known   map[string]int
	docs    map[*dom.Node]int
	order   map[*dom.Node]int

	p     *content.Page
	d     *documentShot
	facts map[*dom.Node][]string // what the scripts of the page know: see "facts" in js/prelude/49_inspect.js

	painted map[*content.Page]*content.Painted
}

func capture(s *Session, c *Call) (any, error) {
	if s.page == nil {
		return nil, &Error{Code: -32000, Message: "Document is not available"}
	}
	o := &shooter{t: s.Nodes(), strings: []string{}, known: map[string]int{}, docs: map[*dom.Node]int{}, order: map[*dom.Node]int{}, painted: map[*content.Page]*content.Painted{}}
	if err := c.Bind(&o.snapshotWish); err != nil {
		return nil, err
	}
	for i, name := range o.Styles {
		if name = js.CanonicalProperty(name); name == "" || strings.HasPrefix(name, "--") {
			return nil, &Error{Code: -32602, Message: "invalid CSS property"}
		}
		o.Styles[i] = name
	}
	docs := o.t.documents()
	for i, doc := range docs {
		o.docs[doc] = i
	}
	if o.Order {
		o.paintOrder(docs[0])
	}
	out := make([]*documentShot, 0, len(docs))
	for _, doc := range docs {
		out = append(out, o.document(doc))
	}
	return map[string]any{"documents": out, "strings": o.strings}, nil
}

// str is the number of a string, -1 for none.
func (o *shooter) str(s string) int {
	if s == "" {
		return -1
	}
	i, ok := o.known[s]
	if !ok {
		i = len(o.strings)
		o.strings, o.known[s] = append(o.strings, s), i
	}
	return i
}

func newRare() *rare[int] { return &rare[int]{Index: []int{}, Value: []int{}} }

func newFlags() *flags { return &flags{Index: []int{}} }

func (o *shooter) document(doc *dom.Node) *documentShot {
	p := o.t.Page(doc)
	o.p = p
	var public, system string
	for _, c := range doc.Children {
		if c.Type == dom.TypeDoctype {
			public, system = c.Attr["public"], c.Attr["system"]
		}
	}
	title, language, encoding := "", "", "UTF-8"
	if v, err := o.t.do(doc, "about"); err == nil {
		if l, _ := v.([]any); len(l) == 3 {
			title, _ = l[0].(string)
			encoding, _ = l[1].(string)
			language, _ = l[2].(string)
		}
	}
	o.d = &documentShot{
		URL: o.str(p.Address()), Base: o.str(p.BaseURL()), Title: o.str(title), Language: o.str(language), Encoding: o.str(encoding),
		Frame: o.str(o.t.FrameIDOf(doc)), Public: o.str(public), System: o.str(system),
		Nodes: &nodeTree{
			Parent: []int{}, Type: []int{}, Name: []int{}, Value: []int{}, Backend: []int{}, Attrs: [][]int{},
			Shadow: newRare(), Text: newRare(), Input: newRare(), Document: newRare(), Pseudo: newRare(), PseudoID: newRare(), Source: newRare(), Origin: newRare(),
			Checked: newFlags(), Selected: newFlags(), Clickable: newFlags(),
		},
		Layout: &layoutTree{Node: []int{}, Styles: [][]int{}, Bounds: []rect{}, Text: []int{}, Stacking: newFlags()},
		Boxes:  &textBoxes{Layout: []int{}, Bounds: []rect{}, Start: []int{}, Length: []int{}},
	}
	_, _, o.d.X, o.d.Y = p.Viewport()
	o.d.W, o.d.H = p.Extent()
	o.d.W, o.d.H = math.Floor(o.d.W), math.Floor(o.d.H)
	o.learn(doc)
	o.node(doc, -1, true)
	return o.d
}

// learn asks the scripts of the page about its elements.
func (o *shooter) learn(doc *dom.Node) {
	o.facts = map[*dom.Node][]string{}
	var l []*dom.Node
	var ids []string
	each(doc, func(n *dom.Node) {
		if n.Type == dom.TypeElement || n.Type == dom.TypeDocument || n.Type == dom.TypeText {
			l = append(l, n)
			ids = append(ids, strconv.Itoa(o.p.JSDOM.ID(n)))
		}
	})
	v, err := o.t.do(doc, "facts", strings.Join(ids, " "), o.Rects)
	got, _ := v.([]any)
	if err != nil || len(got) != len(l) {
		return
	}
	for i, one := range got {
		if s, _ := one.(string); s != "" {
			o.facts[l[i]] = strings.Split(s, "\x00")
		}
	}
}

// fact is what the script says of n by that name.
func (o *shooter) fact(n *dom.Node, name string) (v string, ok bool) {
	for _, f := range o.facts[n] {
		if k, v, _ := strings.Cut(f, "="); k == name {
			return v, true
		}
	}
	return "", false
}

// flat are the children of n in the tree that is shown, but as they stand in the document if
// n is one of the browser's own controls.
func (o *shooter) flat(n *dom.Node) []*dom.Node {
	if n.ShadowRoot != nil {
		return n.ShadowRoot.Children
	}
	if n.Tag == "slot" && n.NS == "" && n.Root().ShadowHost != nil {
		if l := n.AssignedNodes(); len(l) > 0 {
			return l
		}
	}
	return n.Children
}

// node adds n and what is in it. laid says that what n is in is laid out.
func (o *shooter) node(n *dom.Node, parent int, laid bool) {
	d := o.d.Nodes
	i := len(d.Name)
	_, part := PseudoOf(n)
	value := ""
	if n.Type == dom.TypeText || n.Type == dom.TypeComment {
		value = n.Text
	}
	d.Parent, d.Type = append(d.Parent, parent), append(d.Type, nodeType(n))
	d.Name, d.Value = append(d.Name, o.str(n.NodeName())), append(d.Value, o.str(value))
	d.Backend = append(d.Backend, o.t.Backend(n))
	attrs := []int{}
	if n.Type == dom.TypeElement && part == "" {
		for _, s := range attributes(n) {
			attrs = append(attrs, o.str(s))
		}
	}
	d.Attrs = append(d.Attrs, attrs)
	of := n
	if part != "" {
		of = n.Parent
	}
	if root := of.Root(); root != nil && root.ShadowHost != nil {
		d.Shadow.set(i, o.str(shadowType(root)))
	}
	switch n.Type {
	case dom.TypeDocument:
		o.laid(n, i)
	case dom.TypeText:
		if laid && o.textLaid(n) && !(n.Parent != nil && n.Parent.Tag == "textarea" && n.Parent.NS == "") {
			o.laid(n, i)
		}
	case dom.TypeElement:
		show := o.style(n, "display")
		laid = laid && show != "none"
		if laid && show != "contents" {
			o.laid(n, i)
			if part != "" {
				o.written(n, i)
			}
		}
	}
	if _, ok := o.fact(n, "click"); ok {
		d.Clickable.Index = append(d.Clickable.Index, i)
	}
	if n.Type == dom.TypeElement && part == "" {
		if doc := o.t.frameDoc(n); doc != nil {
			if at, ok := o.docs[doc]; ok {
				d.Document.set(i, at)
			}
		}
		for name, to := range map[string]*rare[int]{"area": d.Text, "input": d.Input, "source": d.Source} {
			if v, ok := o.fact(n, name); ok {
				to.set(i, o.str(v))
			}
		}
		for name, to := range map[string]*flags{"checked": d.Checked, "selected": d.Selected} {
			if _, ok := o.fact(n, name); ok {
				to.Index = append(to.Index, i)
			}
		}
		for _, sub := range o.t.pseudos(n) {
			if sub.Tag != "::backdrop" && laid {
				o.node(sub, i, laid)
			}
		}
	}
	if part != "" {
		d.Pseudo.set(i, o.str(pseudoType[part]))
		return
	}
	for _, c := range o.flat(n) {
		o.node(c, i, laid)
	}
}

// style is a computed value of an element or of what stands for a pseudo-element.
func (o *shooter) style(n *dom.Node, name string) string {
	if of, part := PseudoOf(n); of != nil {
		return o.p.ComputedPart(of, part, name)
	}
	return o.p.ComputedStyle(n, name)
}

// up is what n is shown in.
func (o *shooter) up(n *dom.Node) *dom.Node {
	if slot := n.AssignedSlot(); slot != nil {
		return slot
	}
	if n.Parent != nil && n.Parent.ShadowHost != nil {
		return n.Parent.ShadowHost
	}
	return n.Parent
}

// textLaid tells whether the text n is laid out, as Text::TextLayoutObjectIsNeeded does:
// white space is only where something is before it on the line.
func (o *shooter) textLaid(n *dom.Node) bool {
	if n.Text == "" {
		return false
	}
	if strings.Trim(n.Text, " \t\n\r\f") != "" {
		return true
	}
	in := o.up(n)
	for in != nil && in.Type == dom.TypeElement && o.style(in, "display") == "contents" {
		in = o.up(in)
	}
	if in == nil || in.Type != dom.TypeElement {
		return false
	}
	show := o.style(in, "display")
	if strings.Contains(show, "flex") || strings.Contains(show, "grid") || strings.HasPrefix(show, "table") && show != "table-cell" && show != "table-caption" || in.Tag == "select" {
		return false
	}
	if white := o.style(in, "white-space-collapse"); white == "preserve" || white == "preserve-breaks" || white == "break-spaces" {
		return true
	}
	kids := o.flat(in)
	var before *dom.Node
	for _, c := range kids[:max(0, slices.Index(kids, n))] {
		switch {
		case c.Type == dom.TypeText && o.textLaid(c):
			before = c
		case c.Type == dom.TypeElement:
			if s := o.style(c, "display"); s != "none" && s != "contents" && o.style(c, "float") == "none" && !slices.Contains([]string{"absolute", "fixed"}, o.style(c, "position")) {
				before = c
			}
		}
	}
	if before != nil && before.Tag == "br" {
		return false
	}
	inline := before != nil && (before.Type == dom.TypeText || strings.HasPrefix(o.style(before, "display"), "inline"))
	if show == "inline" {
		return before == nil || inline
	}
	return inline
}

func (o *shooter) values(n *dom.Node) []int {
	l := []int{}
	of := n
	if n.Type == dom.TypeText {
		of = o.up(n)
	}
	if of == nil || of.Type != dom.TypeElement {
		return l
	}
	for _, name := range o.Styles {
		l = append(l, o.str(o.style(of, name)))
	}
	return l
}

// laid adds what is known of n, the node i, once it is laid out.
func (o *shooter) laid(n *dom.Node, i int) {
	d := o.d.Layout
	at := len(d.Node)
	d.Node, d.Styles = append(d.Node, i), append(d.Styles, o.values(n))
	bounds := rect{0, 0, 0, 0}
	var lines []content.TextLine
	switch _, part := PseudoOf(n); {
	case n.Type == dom.TypeDocument:
		bounds[2], bounds[3], _, _ = o.p.Viewport()
	case n.Type == dom.TypeText:
		lines = o.p.TextLines(n)
		bounds = around(lines)
	case part != "":
		if q, ok := o.p.QuadsOf(n); ok {
			bounds = o.place(q.Border)
		}
	default:
		if x, y, w, h, ok := o.p.Rect(n); ok {
			bounds = o.place(quad{x, y, x + w, y, x + w, y + h, x, y + h})
		}
	}
	d.Bounds = append(d.Bounds, bounds)
	if o.Rects {
		get := func(name string) rect {
			if _, part := PseudoOf(n); part != "" {
				l := []float64{0, 0, math.Round(bounds[2]), math.Round(bounds[3])}
				if name == "offset" {
					l[0], l[1] = math.Round(bounds[0]), math.Round(bounds[1])
				} else if o.style(n, "display") == "inline" {
					l[2], l[3] = 0, 0
				}
				return l
			}
			l := rect{}
			v, _ := o.fact(n, name)
			for _, s := range strings.Fields(v) {
				f, _ := strconv.ParseFloat(s, 64)
				l = append(l, f)
			}
			return l
		}
		d.Offset, d.Client, d.Scroll = append(d.Offset, get("offset")), append(d.Client, get("client")), append(d.Scroll, get("scroll"))
	}
	if o.Behind || o.Opacity {
		behind, opacity := -1, 1.0
		if _, part := PseudoOf(n); n.Type == dom.TypeElement && part == "" {
			var l []color.NRGBA
			if o.painted[o.p] == nil {
				o.painted[o.p] = o.p.Painted(paintedIn(o.t, o.p))
			}
			if l, opacity = o.painted[o.p].Behind(n); len(l) > 0 {
				behind = o.str(css.RGBText(l[0]))
			}
		}
		if o.Behind {
			d.Behind = append(d.Behind, behind)
		}
		if o.Opacity {
			d.Opacity = append(d.Opacity, float64(float32(opacity)))
		}
	}
	if n.Type == dom.TypeDocument || n.Type == dom.TypeElement && o.stacks(n) || n.Type == dom.TypeText && o.up(n).Type == dom.TypeElement && o.stacks(o.up(n)) {
		d.Stacking.Index = append(d.Stacking.Index, at)
	}
	if o.Order {
		in := n
		for in != nil {
			if _, ok := o.order[in]; ok {
				break
			}
			if of, _ := PseudoOf(in); of != nil {
				in = of
			} else {
				in = o.up(in)
			}
		}
		d.Order = append(d.Order, o.order[in])
	}
	text := ""
	if n.Type == dom.TypeText {
		if text = n.Text; o.up(n) != nil && o.up(n).Type == dom.TypeElement {
			text = transformText(text, o.style(o.up(n), "text-transform"))
		}
	}
	d.Text = append(d.Text, o.str(text))
	o.boxes(at, lines)
}

func (o *shooter) boxes(at int, lines []content.TextLine) {
	for _, l := range lines {
		b := o.d.Boxes
		b.Layout, b.Bounds = append(b.Layout, at), append(b.Bounds, rect{l.X, l.Y, l.W, l.H})
		b.Start, b.Length = append(b.Start, l.From), append(b.Length, l.To-l.From)
	}
}

// written adds the text that the pseudo-element n has.
func (o *shooter) written(n *dom.Node, i int) {
	text, lines := o.p.PartText(n)
	if text == "" && n.Tag == "::marker" { // it is drawn, and a letter in Blink
		text = map[string]string{"disc": "• ", "circle": "◦ ", "square": "▪ ", "disclosure-open": "▾ ", "disclosure-closed": "▸ "}[o.style(n.Parent, "list-style-type")]
	}
	if text == "" {
		return
	}
	d := o.d.Layout
	at := len(d.Node)
	o.laid(n, i)
	d.Bounds[at], d.Text[at] = around(lines), o.str(text)
	o.boxes(at, lines)
}

func transformText(s, how string) string {
	switch how {
	case "uppercase":
		return strings.ToUpper(s)
	case "lowercase":
		return strings.ToLower(s)
	}
	return s
}

// place is the rectangle around q, which is in the window, in the document.
func (o *shooter) place(q quad) rect {
	x0, x1 := min(q[0], q[2], q[4], q[6]), max(q[0], q[2], q[4], q[6])
	y0, y1 := min(q[1], q[3], q[5], q[7]), max(q[1], q[3], q[5], q[7])
	return rect{x0 + o.d.X, y0 + o.d.Y, x1 - x0, y1 - y0}
}

func around(l []content.TextLine) rect {
	if len(l) == 0 {
		return rect{0, 0, 0, 0}
	}
	x0, y0, x1, y1 := l[0].X, l[0].Y, l[0].X+l[0].W, l[0].Y+l[0].H
	for _, b := range l[1:] {
		x0, y0, x1, y1 = min(x0, b.X), min(y0, b.Y), max(x1, b.X+b.W), max(y1, b.Y+b.H)
	}
	return rect{x0, y0, x1 - x0, y1 - y0}
}

// stacks tells whether n is a stacking context.
func (o *shooter) stacks(n *dom.Node) bool {
	is := func(name string, not ...string) bool {
		v := o.style(n, name)
		return v != "" && !slices.Contains(not, v)
	}
	if o.p.Doc.First("html") == n {
		return true
	}
	place := o.style(n, "position")
	if place == "fixed" || place == "sticky" || is("opacity", "1") || is("transform", "none") || is("filter", "none") || is("backdrop-filter", "none") || is("mix-blend-mode", "normal") || is("isolation", "auto") || is("clip-path", "none") || is("mask-image", "none") || is("perspective", "none") || is("translate", "none") || is("scale", "none") || is("rotate", "none") || is("view-transition-name", "none") {
		return true
	}
	if strings.Contains(o.style(n, "contain"), "paint") || strings.Contains(o.style(n, "contain"), "layout") || o.style(n, "contain") == "strict" || o.style(n, "contain") == "content" {
		return true
	}
	if !is("z-index", "auto") {
		return false
	}
	if place != "static" {
		return true
	}
	up := o.up(n)
	if of, _ := PseudoOf(n); of != nil {
		up = of
	}
	show := ""
	if up != nil && up.Type == dom.TypeElement {
		show = o.style(up, "display")
	}
	return strings.HasSuffix(show, "flex") || strings.HasSuffix(show, "grid")
}

// layer is a node that is painted by itself (Blink's PaintLayer).
type layer struct {
	n       *dom.Node
	context bool
	stacked bool
	z       int
	in      []*layer // in it, as they stand in the document
}

// textFields are the types of fields with a text that scrolls.
var textFields = []string{"text", "search", "tel", "url", "email", "password", "number"}

// behind are the colors that may be behind the text of n.
func (t *Nodes) behind(p *content.Page, n *dom.Node) []color.NRGBA {
	p.RefreshStylesIfDue()
	if t.painted.p != p || t.painted.at != p.Styled() || t.painted.l == nil {
		t.painted.p, t.painted.l = p, paintedIn(t, p)
		t.painted.at = p.Styled()
	}
	l, _ := p.Painted(t.painted.l).Behind(n)
	return l
}

// paintedIn are the elements of a page in the order that they are painted: by layers, and
// in one as they stand in the document.
func paintedIn(t *Nodes, p *content.Page) (l []*dom.Node) {
	o := &shooter{t: t, order: map[*dom.Node]int{}}
	o.paintOrder(p.Doc)
	o.p = p
	at := map[*dom.Node]int{}
	var walk func(n *dom.Node, in int)
	walk = func(n *dom.Node, in int) {
		for _, c := range o.flat(n) {
			if c.Type != dom.TypeElement || o.style(c, "display") == "none" {
				continue
			}
			i, ok := o.order[c]
			if !ok {
				i = in
			}
			l, at[c] = append(l, c), i
			walk(c, i)
		}
	}
	walk(p.Doc, 0)
	slices.SortStableFunc(l, func(a, b *dom.Node) int { return cmp.Compare(at[a], at[b]) })
	return l
}

// paintOrder numbers the layers of doc, and of the documents in it, as they are painted.
func (o *shooter) paintOrder(doc *dom.Node) {
	o.p = o.t.Page(doc)
	top := &layer{n: doc, context: true}
	var walk func(n *dom.Node, in *layer)
	walk = func(n *dom.Node, in *layer) {
		for _, c := range append(slices.Clone(o.t.pseudos(n)), o.flat(n)...) {
			if c.Type != dom.TypeElement {
				continue
			}
			show := o.style(c, "display")
			if show == "none" {
				continue
			}
			to := in
			if show != "contents" {
				l := &layer{n: c, context: o.stacks(c)}
				placed := o.style(c, "position") != "static"
				l.stacked = l.context || placed
				if l.context {
					l.z, _ = strconv.Atoi(cmp.Or(strings.TrimPrefix(o.style(c, "z-index"), "auto"), "0"))
				}
				if clips := o.style(c, "overflow-x"); l.stacked || clips != "visible" && clips != "" && show != "inline" || o.t.frameDoc(c) != nil {
					in.in = append(in.in, l)
					to = l
				}
			}
			if _, part := PseudoOf(c); part == "" {
				walk(c, to)
			}
		}
	}
	walk(doc, top)
	var visit func(l *layer)
	// stacked are the layers that l paints by their z-index, those in others too.
	var stacked func(l *layer) []*layer
	stacked = func(l *layer) (out []*layer) {
		for _, c := range l.in {
			if c.stacked {
				out = append(out, c)
			}
			if !c.context {
				out = append(out, stacked(c)...)
			}
		}
		return out
	}
	visit = func(l *layer) {
		o.order[l.n] = len(o.order)
		if l.n.NS == "" && (l.n.Tag == "select" && layout.IsMenu(l.n) || l.n.Tag == "input" && slices.Contains(textFields, forms.Type(l.n))) {
			o.order[&dom.Node{}] = len(o.order) // of what is inside
		}
		if sub := o.t.frameDoc(l.n); sub != nil && l.n.Type == dom.TypeElement {
			p := o.p
			o.paintOrder(sub)
			o.p = p
			return
		}
		var by []*layer
		if l.context {
			by = stacked(l)
			slices.SortStableFunc(by, func(a, b *layer) int { return cmp.Compare(a.z, b.z) })
		}
		for _, c := range by {
			if c.z < 0 {
				visit(c)
			}
		}
		for _, c := range l.in {
			if !c.stacked {
				visit(c)
			}
		}
		for _, c := range by {
			if c.z >= 0 {
				visit(c)
			}
		}
	}
	visit(top)
}
