package devtools

import (
	"cmp"
	"fmt"
	"image/color"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
	"github.com/darianmavgo/gomium/web/snap"
)

// What the page of the overlay (overlaypage.go) is asked to draw, in the words that
// Chromium's inspector_highlight.cc has for it.

// rgba is DOM.RGBA.
type rgba struct {
	R, G, B int
	A       *float64
}

func (c *rgba) color() color.NRGBA {
	if c == nil {
		return color.NRGBA{}
	}
	a := 1.0
	if c.A != nil {
		a = min(max(*c.A, 0), 1)
	}
	return color.NRGBA{byte(c.R), byte(c.G), byte(c.B), uint8(a * 255)}
}

func (c *rgba) text() string { return css.RGBText(c.color()) }

type lineStyle struct {
	Color   *rgba
	Pattern string
}

func (l *lineStyle) put(in obj, name string) {
	if l == nil || l.Color.color() == (color.NRGBA{}) {
		return
	}
	in[name] = obj{"color": l.Color.text(), "pattern": cmp.Or(l.Pattern, "solid")}
}

type boxStyle struct{ FillColor, HatchColor *rgba }

func (b *boxStyle) put(in obj, name string) {
	if b == nil || b.FillColor.color() == (color.NRGBA{}) && b.HatchColor.color() == (color.NRGBA{}) {
		return
	}
	in[name] = obj{"fillColor": b.FillColor.text(), "hatchColor": b.HatchColor.text()}
}

type gridConfig struct {
	ShowGridExtensionLines, ShowPositiveLineNumbers, ShowNegativeLineNumbers bool
	ShowAreaNames, ShowLineNames, ShowTrackSizes                             bool
	GridBorderColor, CellBorderColor, RowLineColor, ColumnLineColor          *rgba
	GridBorderDash                                                           bool
	CellBorderDash, RowLineDash, ColumnLineDash                              *bool
	RowGapColor, RowHatchColor, ColumnGapColor, ColumnHatchColor             *rgba
	AreaBorderColor, GridBackgroundColor                                     *rgba
}

func (g *gridConfig) told() obj {
	rowDash, columnDash := g.RowLineDash, g.ColumnLineDash
	if rowDash == nil && columnDash == nil {
		rowDash, columnDash = g.CellBorderDash, g.CellBorderDash
	}
	row, column := g.RowLineColor, g.ColumnLineColor
	if row == nil && column == nil {
		row, column = g.CellBorderColor, g.CellBorderColor
	}
	out := obj{
		"gridBorderDash": g.GridBorderDash, "rowLineDash": rowDash != nil && *rowDash, "columnLineDash": columnDash != nil && *columnDash,
		"showGridExtensionLines": g.ShowGridExtensionLines, "showPositiveLineNumbers": g.ShowPositiveLineNumbers,
		"showNegativeLineNumbers": g.ShowNegativeLineNumbers, "showAreaNames": g.ShowAreaNames, "showLineNames": g.ShowLineNames,
	}
	for name, c := range map[string]*rgba{
		"gridBorderColor": g.GridBorderColor, "rowLineColor": row, "columnLineColor": column, "rowGapColor": g.RowGapColor,
		"columnGapColor": g.ColumnGapColor, "rowHatchColor": g.RowHatchColor, "columnHatchColor": g.ColumnHatchColor,
		"areaBorderColor": g.AreaBorderColor, "gridBackgroundColor": g.GridBackgroundColor,
	} {
		if c.color() != (color.NRGBA{}) {
			out[name] = c.text()
		}
	}
	return out
}

type flexConfig struct {
	ContainerBorder, LineSeparator, ItemSeparator, CrossAlignment            *lineStyle
	MainDistributedSpace, CrossDistributedSpace, RowGapSpace, ColumnGapSpace *boxStyle
}

type flexItemConfig struct {
	BaseSizeBox                      *boxStyle
	BaseSizeBorder, FlexibilityArrow *lineStyle
}

type containerConfig struct{ ContainerBorder, DescendantBorder *lineStyle }

type snapConfig struct {
	SnapportBorder, SnapAreaBorder        *lineStyle
	ScrollMarginColor, ScrollPaddingColor *rgba
}

type isolationConfig struct{ ResizerColor, ResizerHandleColor, MaskColor *rgba }

// highlightConfig is Overlay.HighlightConfig.
type highlightConfig struct {
	ShowInfo, ShowStyles, ShowRulers, ShowExtensionLines          bool
	ShowAccessibilityInfo                                         *bool
	ContentColor, PaddingColor, BorderColor, MarginColor, outline *rgba
	EventTargetColor, ShapeColor, ShapeMarginColor, CSSGridColor  *rgba
	ColorFormat, ContrastAlgorithm                                string
	GridHighlightConfig                                           *gridConfig
	FlexContainerHighlightConfig                                  *flexConfig
	FlexItemHighlightConfig                                       *flexItemConfig
	ContainerQueryContainerHighlightConfig                        *containerConfig
	ImcbHighlightConfig                                           *heldConfig
}

// The configs of the commands that are for tests.
func testGrid() *gridConfig {
	at := func(r, g, b int) *rgba { return &rgba{r, g, b, new(float64)} }
	return &gridConfig{
		GridBorderColor: at(255, 0, 0), RowLineColor: at(128, 0, 0), ColumnLineColor: at(128, 0, 0), RowGapColor: at(0, 255, 0), ColumnGapColor: at(0, 0, 255),
		RowHatchColor: at(255, 255, 255), ColumnHatchColor: at(128, 128, 128), AreaBorderColor: at(255, 0, 0), GridBackgroundColor: at(255, 0, 0),
		ShowGridExtensionLines: true, ShowPositiveLineNumbers: true, ShowNegativeLineNumbers: true, ShowAreaNames: true, ShowLineNames: true,
		RowLineDash: ptr(true), ColumnLineDash: ptr(true), ShowTrackSizes: true,
	}
}

func testHighlight() *highlightConfig {
	at := func(r, g, b int) *rgba { return &rgba{r, g, b, new(float64)} }
	line, box := &lineStyle{Color: at(255, 0, 0)}, &boxStyle{at(255, 0, 0), at(255, 0, 0)}
	return &highlightConfig{
		ContentColor: at(255, 0, 0), outline: at(128, 0, 0), PaddingColor: at(0, 255, 0), BorderColor: at(0, 0, 255), MarginColor: at(255, 255, 255),
		ShapeColor: at(0, 0, 0), ShapeMarginColor: at(128, 128, 128), ShowInfo: true, ShowRulers: true, ShowExtensionLines: true,
		GridHighlightConfig: testGrid(), FlexContainerHighlightConfig: &flexConfig{
			ContainerBorder: line, LineSeparator: line, ItemSeparator: line, CrossAlignment: line,
			MainDistributedSpace: box, CrossDistributedSpace: box, RowGapSpace: box, ColumnGapSpace: box,
		}, FlexItemHighlightConfig: &flexItemConfig{BaseSizeBox: box, BaseSizeBorder: line, FlexibilityArrow: line},
	}
}

// outlineOf is a closed line through the corners of q, which are x and y each.
func outlineOf(q quad) []any {
	return points("M", q[0], q[1], "L", q[2], q[3], "L", q[4], q[5], "L", q[6], q[7], "Z")
}

func points(l ...any) []any {
	for i, v := range l {
		if f, ok := v.(float64); ok {
			l[i] = float64(float32(f))
		}
	}
	return l
}

// highlighter makes highlights of nodes.
type highlighter struct {
	t    *Nodes
	zoom float64 // pixels of the overlay in one of the page
	x, y float64 // what the overlay's top left shows of the page's window
}

// quads are the boxes of n.
func (h highlighter) quads(n *dom.Node) (content.Quads, bool) {
	q, ok := h.t.Quads(n)
	h.larger(&q.Content, &q.Padding, &q.Border, &q.Margin)
	return q, ok
}

// drawn is where the part n of a drawing is.
func (h highlighter) drawn(p *content.Page, n *dom.Node) (quad, bool) {
	_, q, ok := p.DrawnQuad(n)
	h.t.out(p, &q)
	h.larger(&q)
	return q, ok
}

func (h highlighter) larger(l ...*quad) {
	if h.zoom == 1 && h.x == 0 && h.y == 0 {
		return
	}
	for _, q := range l {
		for i := range q {
			q[i] = (q[i] - [2]float64{h.x, h.y}[i%2]) * h.zoom
		}
	}
}

func (h highlighter) local(n *dom.Node, x, y, w, ht float64) quad {
	p := h.t.Page(n)
	q := p.LocalQuad(n, x, y, w, ht)
	h.t.out(p, &q)
	h.larger(&q)
	return q
}

func aPath(q quad, fill, outline *rgba, name string) obj {
	o := obj{"path": outlineOf(q), "fillColor": fill.text()}
	if outline.color() != (color.NRGBA{}) {
		o["outlineColor"] = outline.text()
	}
	if name != "" {
		o["name"] = name
	}
	return o
}

// node is the highlight of n.
func (h highlighter) node(n *dom.Node, c *highlightConfig, info bool) obj {
	out := obj{"showRulers": c.ShowRulers, "showExtensionLines": c.ShowExtensionLines, "showAccessibilityInfo": c.ShowAccessibilityInfo == nil || *c.ShowAccessibilityInfo, "colorFormat": "hex"}
	switch c.ColorFormat {
	case "rgb", "hsl", "hwb":
		out["colorFormat"] = c.ColorFormat
	}
	paths := []obj{}
	defer func() { out["paths"] = paths }()
	p := h.t.Page(n)
	if p == nil {
		return out
	}
	if _, shape, around, ok := h.shape(n); ok {
		if paths = append(paths, obj{"path": shape, "fillColor": c.ShapeColor.text()}); around != nil {
			paths = append(paths, obj{"path": around, "fillColor": c.ShapeMarginColor.text()})
		}
	}
	of, tag := PseudoOf(n)
	if info && (n.Type == dom.TypeElement || n.Type == dom.TypeText) {
		o := h.info(p, n, of, tag)
		if c.ShowStyles && n.Type == dom.TypeElement {
			h.styles(p, n, of, tag, c, o)
		}
		o["showAccessibilityInfo"] = out["showAccessibilityInfo"]
		out["elementInfo"] = o
	}
	if n.NS != "" && n.Type == dom.TypeElement && p.BoxName(n) != "LayoutSVGRoot" {
		if l, _, _, _, _ := h.t.wordQuads(n); l != nil {
			for _, q := range l {
				h.larger(&q)
				paths = append(paths, aPath(q, c.ContentColor, c.outline, ""))
			}
			return out
		}
		if q, ok := h.drawn(p, n); ok {
			paths = append(paths, aPath(q, c.ContentColor, c.outline, ""))
		}
		return out
	}
	q, ok := h.quads(n)
	if !ok {
		return out
	}
	paths = append(paths, aPath(q.Content, c.ContentColor, c.outline, "content"), aPath(q.Padding, c.PaddingColor, nil, "padding"),
		aPath(q.Border, c.BorderColor, nil, "border"), aPath(q.Margin, c.MarginColor, nil, "margin"))
	if n.Type != dom.TypeElement {
		return out
	}
	if g := c.GridHighlightConfig; g != nil || c.CSSGridColor != nil {
		if c.CSSGridColor != nil {
			g = &gridConfig{RowLineColor: c.CSSGridColor, ColumnLineColor: c.CSSGridColor, RowLineDash: ptr(true), ColumnLineDash: ptr(true)}
		}
		if o := h.grid(n, g); o != nil {
			out["gridInfo"] = []obj{o}
		}
	}
	if c.FlexContainerHighlightConfig != nil {
		if o := h.flex(n, c.FlexContainerHighlightConfig); o != nil {
			out["flexInfo"] = []obj{o}
		}
	}
	if c.FlexItemHighlightConfig != nil && p.InFlex(n) {
		out["flexItemInfo"] = []obj{h.flexItem(n, c.FlexItemHighlightConfig)}
	}
	if c.ContainerQueryContainerHighlightConfig != nil {
		if o := h.container(n, c.ContainerQueryContainerHighlightConfig); o != nil {
			out["containerQueryInfo"] = []obj{o}
		}
	}
	if c.ImcbHighlightConfig != nil {
		if o := h.heldBy(n, c.ImcbHighlightConfig); o != nil {
			out["imcbInfo"] = []obj{o}
		}
	}
	return out
}

// numberText is a number as Chromium writes those of 32 bits.
func numberText(v float64) string { return strconv.FormatFloat(float64(float32(v)), 'g', 6, 64) }

// info is what the tooltip says.
func (h highlighter) info(p *content.Page, n, of *dom.Node, tag string) obj {
	if n.Type == dom.TypeText {
		q, ok := p.QuadsOf(n)
		if !ok {
			return obj{}
		}
		in64 := func(v float64) string { return strconv.FormatFloat(math.Floor(v*64)/64, 'f', -1, 64) }
		return obj{"nodeWidth": in64(q.Width), "nodeHeight": in64(q.Height), "tagName": "#text"}
	}
	el := n
	if of != nil {
		el = of
	}
	out := obj{"tagName": strings.ToLower(el.Tag), "idValue": el.Get("id")}
	var b strings.Builder
	seen := map[string]bool{}
	for _, c := range strings.Fields(el.Get("class")) {
		if !seen[c] {
			seen[c] = true
			b.WriteString("." + c)
		}
	}
	if of != nil {
		b.WriteString("::" + strings.TrimLeft(tag, ":"))
	}
	if b.Len() > 0 {
		out["className"] = b.String()
	}
	name := p.BoxName(n)
	if name == "" {
		return out
	}
	var width, height float64
	if x, y, w, ht, ok := p.Rect(n); ok {
		width, height = w, ht
		_, _ = x, y
	} else if l, _, _, _, _ := h.t.wordQuads(n); l != nil {
		width, height = extent(l)
	} else if q, _, ok := p.DrawnQuad(n); ok {
		width = max(q[0], q[2], q[4], q[6]) - min(q[0], q[2], q[4], q[6])
		height = max(q[1], q[3], q[5], q[7]) - min(q[1], q[3], q[5], q[7])
	} else if q, ok := p.QuadsOf(n); ok {
		width, height = q.Width, q.Height
	}
	out["nodeWidth"], out["nodeHeight"] = numberText(width), numberText(height)
	out["isKeyboardFocusable"] = of == nil && p.KeyboardFocusable(n)
	out["accessibleName"], out["accessibleRole"] = "", ""
	if of == nil {
		out["accessibleName"], out["accessibleRole"] = p.Name(n), p.Role(n)
		if n.Tag == "svg" && out["accessibleName"] == "" && n.Get("role") == "" && !slices.ContainsFunc(n.Children, func(k *dom.Node) bool { return k.Type == dom.TypeElement }) {
			out["accessibleRole"] = "" // an empty drawing isn't in Chromium's accessibility tree
		}
	}
	out["layoutObjectName"] = name
	return out
}

func hexText(c color.NRGBA) string { return fmt.Sprintf("#%02X%02X%02X%02X", c.R, c.G, c.B, c.A) }

func colorParts(c color.NRGBA) []float64 {
	l := make([]float64, 4)
	for i, v := range [4]uint8{c.R, c.G, c.B, c.A} {
		l[i] = float64(float32(v) / 255)
	}
	return l
}

func (h highlighter) styles(p *content.Page, n, of *dom.Node, tag string, c *highlightConfig, info obj) {
	say := func(prop string) string {
		if of != nil {
			return p.ComputedPart(of, tag, prop)
		}
		return p.ComputedStyle(n, prop)
	}
	props := []string{"padding", "margin", "background-color"}
	if slices.ContainsFunc(n.Children, func(k *dom.Node) bool { return k.Type == dom.TypeText }) {
		props = append(props, "color", "font-family", "font-size", "line-height")
	}
	style := obj{}
	for _, prop := range props {
		v := say(prop)
		if !strings.HasSuffix(prop, "color") {
			style[prop] = v
			continue
		}
		at, _, ok := css.ParseColor(v)
		if !ok {
			continue
		}
		style[prop], style[prop+"-unclamped-rgba"] = hexText(at), colorParts(at)
		if !strings.HasPrefix(v, "rgb") {
			if l, ok := css.ColorParts(v); ok {
				style[prop+"-unclamped-rgba"] = [4]float64{float64(float32(l[0])), float64(float32(l[1])), float64(float32(l[2])), float64(float32(l[3]))}
			}
			style[prop+"-css-text"] = v
		}
	}
	info["style"] = style
	if of != nil {
		return
	}
	if l := h.t.behind(p, n); len(l) == 1 {
		clear := 1.0
		for up := n; up != nil; up = up.Up() {
			if st := p.Styles[up]; st != nil {
				clear *= st.Opacity
			}
		}
		info["contrast"] = obj{
			"fontSize": say("font-size"), "fontWeight": say("font-weight"), "backgroundColor": hexText(l[0]), "backgroundColorUnclampedRgba": colorParts(l[0]),
			"backgroundColorCssText": css.RGBText(l[0]), "contrastAlgorithm": cmp.Or(c.ContrastAlgorithm, "aa"), "textOpacity": float64(float32(clear)),
		}
	}
}

// unit is v in the 64ths of a pixel that Chromium's layout counts in.
func unit(v float64) float64 { return math.Floor(v*64+1e-3) / 64 }

// axis is what a highlight needs of the columns or the rows of a grid.
type axis struct {
	layout.GridAxis
	rtl   bool
	shift float64 // of columns that go from the right to the left
}

func (a *axis) at(i int) float64 {
	if a.rtl {
		return a.Lines[len(a.Lines)-1] + a.Lines[0] - a.Lines[i]
	}
	return a.Lines[i]
}

func (h highlighter) grid(n *dom.Node, c *gridConfig) obj {
	p := h.t.Page(n)
	if p == nil {
		return nil
	}
	cols, rows, areas, ok := p.GridOf(n)
	if !ok {
		return nil
	}
	for _, a := range []*layout.GridAxis{&cols, &rows} {
		for i, v := range a.Lines {
			a.Lines[i] = unit(v)
		}
		a.Gap, a.Between = unit(a.Gap), unit(a.Between)
	}
	x, y := axis{GridAxis: cols}, axis{GridAxis: rows}
	nc, nr := len(x.Lines), len(y.Lines)
	if x.rtl = p.ComputedStyle(n, "direction") == "rtl"; x.rtl {
		_, _, w, _, _ := p.Rect(n)
		x.shift = w - x.Lines[nc-1] - px(p.ComputedStyle(n, "padding-left")) - px(p.ComputedStyle(n, "border-left-width"))
	}
	point := func(ax, ay float64) obj {
		q := h.local(n, ax, ay, 0, 0)
		return obj{"x": unit(q[0]), "y": unit(q[1])}
	}
	left, width := x.Lines[0], x.Lines[nc-1]-x.Lines[0]
	if x.rtl {
		left += x.shift
	}
	top, height := y.Lines[0], y.Lines[nr-1]-y.Lines[0]
	one := h.local(n, 0, 0, 1, 1)
	turn := math.Atan2(one[4]-one[0], one[1]-one[5])
	if turn < 0 {
		turn += 2 * math.Pi
	}
	out := obj{
		"rotationAngle": int(math.Round(turn*180/math.Pi)) - 135, "writingMode": p.ComputedStyle(n, "writing-mode"), "isPrimaryGrid": true,
		"gridHighlightConfig": c.told(), "gridBorder": outlineOf(h.local(n, left, top, width, height)),
	}

	if out["writingMode"] == "vertical-lr" {
		out["writingModeRoot"] = point(px(p.ComputedStyle(n, "padding-left"))+px(p.ComputedStyle(n, "border-left-width")), px(p.ComputedStyle(n, "padding-top"))+px(p.ComputedStyle(n, "border-top-width")))
	}

	// The lines and what is between them.
	draw := func(a *axis, columns bool) (lines, gaps []any) {
		lines, gaps = []any{}, []any{}
		last := len(a.Lines) - 1
		for i := 1; i <= last; i++ {
			start, size := a.at(i-1), a.Lines[i]-a.Lines[i-1]
			if i != last {
				size -= a.Between
			}
			if a.rtl {
				start += a.shift - size
			}
			end := i == last || a.Between > 0
			if a.rtl {
				end = i == 1 || a.Between > 0
			}
			if columns {
				q := h.local(n, start, top, size, height)
				lines = append(lines, points("M", q[0], q[1], "L", q[6], q[7])...)
				if end {
					lines = append(lines, points("M", q[4], q[5], "L", q[2], q[3])...)
				}
			} else {
				q := h.local(n, left, start, width, size)
				lines = append(lines, points("M", q[0], q[1], "L", q[2], q[3])...)
				if end {
					lines = append(lines, points("M", q[4], q[5], "L", q[6], q[7])...)
				}
			}
			if i == last {
				continue
			}
			if at := a.at(i); !columns {
				gaps = append(gaps, outlineOf(h.local(n, left, at-a.Between, width, a.Between))...)
			} else if a.rtl {
				gaps = append(gaps, outlineOf(h.local(n, at+a.shift, top, a.Between, height))...)
			} else {
				gaps = append(gaps, outlineOf(h.local(n, at-a.Between, top, a.Between, height))...)
			}
		}
		return lines, gaps
	}
	out["rows"], out["rowGaps"] = draw(&y, false)
	out["columns"], out["columnGaps"] = draw(&x, true)

	// place is a point on the line main of a, beside the first or the last line of the other axis.
	place := func(a *axis, main float64, far bool) obj {
		if a == &x {
			if far {
				return point(main, y.Lines[nr-1])
			}
			return point(main, y.Lines[0])
		}
		if far {
			return point(x.at(nc-1)+x.shift, main)
		}
		return point(x.at(0)+x.shift, main)
	}
	for _, k := range []struct {
		a             *axis
		name, capital string
	}{{&x, "column", "Column"}, {&y, "row", "Row"}} {
		a, last := k.a, len(k.a.Lines)-1
		half := unit(a.Between / 2)
		if a.rtl {
			half = -half
		}
		if c.ShowTrackSizes {
			sizes := []obj{}
			for i := 1; i <= last; i++ {
				size := a.Lines[i] - a.Lines[i-1]
				if i != last {
					size -= a.Between
				}
				middle := a.at(i-1) + unit(size/2)
				if a.rtl {
					middle = a.shift + a.at(i-1) - unit(size/2)
				}
				o := place(a, middle, false)
				o["computedSize"] = size
				if i-1 < len(a.Authored) {
					o["authoredSize"] = a.Authored[i-1]
				}
				sizes = append(sizes, o)
			}
			out[k.name+"TrackSizes"] = sizes
		}
		if c.ShowPositiveLineNumbers {
			l := []obj{}
			for i := 0; i <= last; i++ {
				gap := half
				if i == 0 || i == last {
					gap = 0
				}
				l = append(l, place(a, a.at(i)+a.shift-gap, false))
			}
			out["positive"+k.capital+"LineNumberPositions"] = l
		}
		if c.ShowNegativeLineNumbers {
			l := []obj{place(a, a.at(0)+a.shift, true)}
			for i := 1; i <= a.Explicit && i <= last; i++ {
				gap := half
				if i == a.Explicit && i == last {
					gap = 0
				}
				l = append(l, place(a, a.at(i)+a.shift-gap, true))
			}
			out["negative"+k.capital+"LineNumberPositions"] = l
		}
		if c.ShowLineNames {
			l := []obj{}
			half := unit(a.Gap / 2)
			if a.rtl {
				half = -half
			}
			for _, m := range []map[string][]int{a.Names, a.Implied} {
				for _, name := range slices.Sorted(maps.Keys(m)) {
					for _, i := range m[name] {
						if i < 0 || i > last {
							continue
						}
						gap := half
						if i == 0 || i == last {
							gap = 0
						}
						var o obj
						if a == &x {
							o = point(a.at(i)-gap, y.Lines[0])
						} else {
							o = point(x.at(0), a.at(i)-gap)
						}
						o["name"] = name
						l = append(l, o)
					}
				}
			}
			out[k.name+"LineNameOffsets"] = l
		}
	}
	if c.ShowAreaNames {
		l := obj{}
		for name, a := range areas {
			if a.Col1 >= nc || a.Row1 >= nr {
				continue
			}
			x0, x1, y0, y1 := x.at(a.Col0)+x.shift, x.at(a.Col1)+x.shift, y.at(a.Row0), y.at(a.Row1)
			if a.Row1 != nr-1 {
				y1 -= y.Gap
			}
			if a.Col1 == nc-1 {
			} else if x.rtl {
				x1 += x.Gap
			} else {
				x1 -= x.Gap
			}
			l[name] = outlineOf(h.local(n, x0, y0, x1-x0, y1-y0))
		}
		out["areaNames"] = l
	}
	return out
}

func px(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSuffix(s, "px"), 64)
	return v
}

func (h highlighter) flex(n *dom.Node, c *flexConfig) obj {
	p := h.t.Page(n)
	if p == nil {
		return nil
	}
	flex, ok := p.FlexOf(n)
	if !ok {
		return nil
	}
	q, _ := h.quads(n)
	way := p.ComputedStyle(n, "flex-direction")
	column := strings.HasPrefix(way, "column")
	lines := [][]obj{}
	for _, line := range flex {
		l := []obj{}
		for _, it := range line {
			l = append(l, obj{"itemBorder": outlineOf(h.local(n, unit(it.X), unit(it.Y), unit(it.X+it.W)-unit(it.X), unit(it.Y+it.H)-unit(it.Y))), "baseline": float64(float32(unit(it.Baseline)))})
		}
		lines = append(lines, l)
	}
	config := obj{}
	c.ContainerBorder.put(config, "containerBorder")
	c.LineSeparator.put(config, "lineSeparator")
	c.ItemSeparator.put(config, "itemSeparator")
	c.MainDistributedSpace.put(config, "mainDistributedSpace")
	c.CrossDistributedSpace.put(config, "crossDistributedSpace")
	c.RowGapSpace.put(config, "rowGapSpace")
	c.ColumnGapSpace.put(config, "columnGapSpace")
	c.CrossAlignment.put(config, "crossAlignment")
	along, across := px(p.ComputedStyle(n, "column-gap")), px(p.ComputedStyle(n, "row-gap"))
	if column {
		along, across = across, along
	}
	return obj{
		"containerBorder": outlineOf(q.Content), "lines": lines, "isHorizontalFlow": !column, "isReverse": strings.HasSuffix(way, "reverse"),
		"alignItemsStyle": p.ComputedStyle(n, "align-items"), "mainGap": along, "crossGap": across, "flexContainerHighlightConfig": config,
	}
}

func (h highlighter) flexItem(n *dom.Node, c *flexItemConfig) obj {
	p := h.t.Page(n)
	size, column, border, ok := p.BaseSizeOf(n)
	if !ok {
		return obj{}
	}
	q, _ := p.QuadsOf(n)
	x, y, w, ht := 0.0, 0.0, q.Width, q.Height
	sizing := "border"
	if !border {
		side := func(name string) float64 {
			return px(p.ComputedStyle(n, "padding-"+name)) + px(p.ComputedStyle(n, "border-"+name+"-width"))
		}
		sizing, x, y = "content", side("left"), side("top")
		w, ht = w-x-side("right"), ht-y-side("bottom")
	}
	if column {
		ht = size
	} else {
		w = size
	}
	config := obj{}
	c.BaseSizeBox.put(config, "baseSizeBox")
	c.BaseSizeBorder.put(config, "baseSizeBorder")
	c.FlexibilityArrow.put(config, "flexibilityArrow")
	return obj{
		"baseSize": float64(float32(size)), "isHorizontalFlow": !column, "boxSizing": sizing,
		"baseSizePath": outlineOf(h.local(n, x, y, w, ht)), "flexItemHighlightConfig": config,
	}
}

func (h highlighter) container(n *dom.Node, c *containerConfig) obj {
	q, ok := h.quads(n)
	if !ok {
		return nil
	}
	config := obj{}
	c.ContainerBorder.put(config, "containerBorder")
	c.DescendantBorder.put(config, "descendantBorder")
	out := obj{"containerBorder": outlineOf(q.Content), "containerQueryContainerHighlightConfig": config}
	if config["descendantBorder"] != nil {
		l := []obj{}
		for _, in := range h.t.Page(n).Querying(n) {
			if q, ok := h.quads(in); ok {
				l = append(l, obj{"descendantBorder": outlineOf(q.Content)})
			}
		}
		out["queryingDescendants"] = l
	}
	return out
}

func (h highlighter) snaps(n *dom.Node, c *snapConfig) obj {
	p := h.t.Page(n)
	if p == nil {
		return nil
	}
	b, at, ok := p.SnapsOf(n)
	if !ok {
		return nil
	}
	window := n == p.Doc.First("html")
	bx, by, _, _, _ := p.Rect(n)
	shown := func(r snap.Rect, scrolled bool) []any {
		x, y := r[0], r[1]
		if scrolled {
			x, y = x-at[0], y-at[1]
		}
		var q quad
		if window {
			q = quad{x, y, x + r[2] - r[0], y, x + r[2] - r[0], y + r[3] - r[1], x, y + r[3] - r[1]}
			h.t.out(p, &q)
			h.larger(&q)
		} else {
			_, _ = bx, by
			q = h.local(n, x, y, r[2]-r[0], r[3]-r[1])
		}
		return outlineOf(q)
	}
	q, _ := h.quads(n)
	if window {
		q, _ = h.quads(p.Doc)
	}
	areas := slices.Clone(b.Areas)
	slices.SortStableFunc(areas, func(x, y snap.Area) int {
		return cmp.Or(cmp.Compare(x.Rect[1], y.Rect[1]), cmp.Compare(x.Rect[0], y.Rect[0]))
	})
	l := []obj{}
	names := map[snap.Align]string{snap.None: "none", snap.Start: "start", snap.Center: "center", snap.End: "end"}
	for _, a := range areas {
		o := obj{"path": shown(a.Rect, true)}
		if box, ok := h.quads(a.Node); ok {
			o["borderBox"] = outlineOf(box.Border)
		}
		both := a.Align[0] != snap.None && a.Align[1] != snap.None
		if b.Axes[1] && (!b.Pair || both) {
			o["alignBlock"] = names[a.Align[1]]
		}
		if b.Axes[0] && (!b.Pair || both) {
			o["alignInline"] = names[a.Align[0]]
		}
		if a.Stop {
			o["snapStop"] = "always"
		}
		l = append(l, o)
	}
	out := obj{
		"snapport": shown(b.Rect, false), "paddingBox": outlineOf(q.Padding), "snapAreas": l,
		"scrollMarginColor": c.ScrollMarginColor.text(), "scrollPaddingColor": c.ScrollPaddingColor.text(),
	}
	c.SnapportBorder.put(out, "snapportBorder")
	c.SnapAreaBorder.put(out, "snapAreaBorder")
	return out
}

func (h highlighter) isolated(n *dom.Node, c *isolationConfig, index int) obj {
	p := h.t.Page(n)
	if p == nil {
		return nil
	}
	q, ok := p.QuadsOf(n)
	if !ok {
		return nil
	}
	side := func(name string) float64 {
		return px(p.ComputedStyle(n, "padding-"+name)) + px(p.ComputedStyle(n, "border-"+name+"-width"))
	}
	x, y := side("left"), side("top")
	w, ht := q.Width-x-side("right"), q.Height-y-side("bottom")
	corner := h.local(n, x, y, 0, 0)
	const size = 20
	return obj{
		"currentX": corner[0], "currentY": corner[1], "currentWidth": px(p.ComputedStyle(n, "width")), "currentHeight": px(p.ComputedStyle(n, "height")),
		"widthResizerBorder": outlineOf(h.local(n, x+w, y, size, ht)), "heightResizerBorder": outlineOf(h.local(n, x, y+ht, w, size)),
		"bidirectionResizerBorder": outlineOf(h.local(n, x+w, y+ht, size, size)), "highlightIndex": index,
		"isolationModeHighlightConfig": obj{"resizerColor": c.ResizerColor.text(), "resizerHandleColor": c.ResizerHandleColor.text(), "maskColor": c.MaskColor.text()},
	}
}
