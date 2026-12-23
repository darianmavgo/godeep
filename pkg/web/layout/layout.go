// Package layout builds a block and inline box tree from a DOM and computed
// styles. Floats, flex, grid, absolute positioning, and margin collapsing
// are not implemented. A specified height is a minimum so overflow stays visible.
package layout

import (
	"image"
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/raster"
)

// Box is a border box in document coordinates.
type Box struct {
	Node     *dom.Node
	Anon     bool // holds a parent's bare text; Style is the parent's
	Style    *css.Style
	X, Y     float64
	W, H     float64
	ContentW float64
	ContentH float64
	Pad      [4]float64 // top right bottom left
	BorderW  [4]float64
	Margin   [4]float64
	Focused  bool
	CaretX   float64
	CaretY   float64
	CaretH   float64

	Children  []*Box
	Lines     []Line
	Image     image.Image
	BGImage   image.Image
	MaskImage image.Image
}

// Line is one line box. Y is the top of the line in document coordinates.
type Line struct {
	Y, H, Baseline float64
	Runs           []Run
}

// Run is text, an atomic image, or an atomic inline box (inline-block/inline-flex) on a line.
type Run struct {
	Text       string
	X, W       float64
	Face       *skia.Face
	Color      color.NRGBA
	Img        image.Image
	ImgW, ImgH float64
	Box        *Box       // atomic inline box (inline-block, inline-flex, inline-table, inline-grid)
	Node       *dom.Node  // element the run came from (a text's parent, or the img/canvas)
	Style      *css.Style // computed style for replaced inline runs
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
			for n := run.Node; n != nil && n != b.Node; n = n.Parent {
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

// LayoutWithFocus lays out the document and marks focused for caret/focus ring painting.
func LayoutWithFocus(doc *dom.Node, styles map[*dom.Node]*css.Style, replaced map[*dom.Node]image.Image, fonts *skia.Fonts, viewport float64, focused *dom.Node) *Box {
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
		}
	}
	_, vh := css.Viewport()
	e := &engine{
		styles:    styles,
		replaced:  replaced,
		fonts:     fonts,
		focused:   focused,
		intrCache: map[intrKey]float64{},
		posCB:     [4]float64{0, 0, viewport, vh},
		quirks:    isQuirksDoc(doc),
	}
	icbH := vh
	if icbH <= 0 {
		icbH = -1
	}
	return e.layoutBlock(el, 0, 0, viewport, icbH)
}

type intrKey struct {
	node *dom.Node
	cbW  int64 // rounded to 0.25px to avoid float noise
}

type floatRect struct {
	side string // "left" or "right"
	x, y float64
	w, h float64
}

type engine struct {
	styles       map[*dom.Node]*css.Style
	pseudoStyles map[*dom.Node]*css.Style
	pseudoBefore map[*dom.Node]*dom.Node
	pseudoAfter  map[*dom.Node]*dom.Node
	replaced     map[*dom.Node]image.Image
	fonts        *skia.Fonts
	focused      *dom.Node
	intrCache    map[intrKey]float64
	posCB        [4]float64 // nearest positioned ancestor padding box [x, y, w, h]
	floats       []floatRect
	quirks       bool // true when document is in HTML quirks mode (no <!DOCTYPE>)
}

func isQuirksDoc(doc *dom.Node) bool {
	if doc == nil || doc.Type != dom.TypeDocument {
		return false
	}
	for _, c := range doc.Children {
		if c.Type == dom.TypeDoctype {
			return false
		}
	}
	return true
}

func (e *engine) floatBoundsAt(y, h, left, right float64) (float64, float64) {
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
	if h < 1 {
		h = 1
	}
	best := math.Inf(1)
	found := false
	for _, f := range e.floats {
		if f.y+f.h > y+0.01 && f.y < y+h-0.01 {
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

func (e *engine) style(n *dom.Node) *css.Style {
	if n != nil {
		if s, ok := e.styles[n]; ok && s != nil {
			return s
		}
		if s, ok := e.pseudoStyles[n]; ok && s != nil {
			return s
		}
	}
	return css.Initial()
}

func (e *engine) layoutBlock(n *dom.Node, x, y, cbW, cbH float64) *Box {
	if n == nil || n.Type != dom.TypeElement {
		return nil
	}
	st := e.style(n)
	if st.Display == "none" || n.HasAttr("hidden") || n.HasAttr("popover") || (n.Tag == "dialog" && !n.HasAttr("open")) {
		return nil
	}
	if n.Tag == "input" && strings.EqualFold(n.Get("type"), "hidden") {
		return nil
	}
	font := st.FontSize
	pad := resolveSides(st.Padding, font, cbW)
	bw := st.BorderWidth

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

	repl, isRepl := e.replacedElem(n)
	if isRepl {
		contentW, specH = replacedSize(n, repl, contentW, specH, widthSet, heightSet)
		// Per SVG / CSS Sizing spec, an <svg> with only a viewBox (no width/height
		// attributes or CSS lengths) has an aspect ratio but no fixed intrinsic size,
		// so it fits its containing block instead of expanding to raw viewBox units (e.g. 960x960).
		if n.Tag == "svg" && !widthSet && !heightSet && n.Get("width") == "" && n.Get("height") == "" && cbW > 0 && contentW > cbW {
			if contentW > 0 {
				specH = specH * cbW / contentW
			}
			contentW = cbW
		}
		widthSet, heightSet = true, true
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
		if n.Tag == "input" {
			if t := strings.ToLower(strings.TrimSpace(n.Get("type"))); t == "checkbox" || t == "radio" {
				contentW = 14
				widthSet = true
			}
		}
		if !widthSet && (n.Tag == "input" || n.Tag == "textarea") && st.Display == "inline-block" && st.FlexGrow == 0 && contentW > 220 {
			contentW = 220
		} else if n.Tag == "button" && st.Display == "inline-block" {
			intr := e.intrinsicBorderBoxWidth(n, cbW) - pad[1] - pad[3] - bw[1] - bw[3]
			if intr > 0 && intr < contentW {
				contentW = intr
			}
			widthSet = true
		} else if !widthSet && (st.Float == "left" || st.Float == "right") {
			intr := e.intrinsicBorderBoxWidth(n, cbW) - pad[1] - pad[3] - bw[1] - bw[3]
			if intr > 0 && intr < contentW {
				contentW = intr
			}
			widthSet = true
		}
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
	if isRepl && st.MaxHeight.Unit != css.UnitAuto {
		if mh, ok := css.Resolve(st.MaxHeight, font, cbH); ok {
			if st.BoxSizing == "border-box" {
				mh -= pad[0] + pad[2] + bw[0] + bw[2]
			}
			if mh >= 0 && specH > mh {
				if st.Width.Unit == css.UnitAuto && specH > 0 {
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
			specH = contentW / st.AspectRatio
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
		}
	}

	b := &Box{
		Node: n, Style: st,
		X: x + ml, Y: y + mt,
		Pad: pad, BorderW: bw, ContentW: contentW,
		Margin: [4]float64{mt, mr, mb, ml},
	}
	if !isRepl && st.BackgroundImage != "" {
		if img := e.replaced[n]; img != nil {
			b.BGImage = img
		} else if st.BGImg != nil {
			b.BGImage = st.BGImg
		}
	}
	if !isRepl && st.MaskImage != "" && st.MaskImg != nil {
		b.MaskImage = st.MaskImg
	}
	if isRepl {
		b.ContentH = specH
		b.W = contentW + pad[1] + pad[3] + bw[1] + bw[3]
		b.H = specH + pad[0] + pad[2] + bw[0] + bw[2]
		b.Image = repl
		return b
	}

	contentX := b.X + bw[3] + pad[3]
	contentY := b.Y + bw[0] + pad[0]
	childCBH := -1.0
	if heightSet {
		childCBH = specH
	}
	var contentH float64
	var absNodes []*dom.Node

	savedPosCB := e.posCB
	if st.Position != "" && st.Position != "static" {
		padW := contentW + pad[1] + pad[3]
		padH := specH + pad[0] + pad[2]
		if !heightSet {
			padH = savedPosCB[3]
		}
		e.posCB = [4]float64{b.X + bw[3], b.Y + bw[0], padW, padH}
	}
	defer func() { e.posCB = savedPosCB }()

	establishesBFC := st.Overflow == "hidden" ||
		st.Float == "left" || st.Float == "right" ||
		st.Position == "absolute" || st.Position == "fixed" ||
		st.Display == "inline-block" || st.Display == "table" || st.Display == "inline-table" ||
		st.Display == "table-cell" || st.Display == "flex" || st.Display == "inline-flex" ||
		st.Display == "grid" || st.Display == "inline-grid" ||
		(n.Tag == "html" || n.Tag == "body")
	savedFloats := e.floats
	if establishesBFC {
		e.floats = nil
	}
	defer func() {
		if establishesBFC {
			e.floats = savedFloats
		}
	}()

	switch {
	case (n.Tag == "input" || n.Tag == "textarea") && len(n.Children) == 0:
		contentH = e.layoutInput(b, n, st, contentX, contentY, contentW, specH, heightSet)
	case st.Display == "table" || st.Display == "inline-table":
		contentH = e.layoutTable(b, n, st, contentX, contentY, contentW, &absNodes)
	case st.Display == "grid" || st.Display == "inline-grid":
		contentH = e.layoutGrid(b, n, st, contentX, contentY, contentW, specH, heightSet, &absNodes)
	case st.Display == "flex" || st.Display == "inline-flex":
		contentH = e.layoutFlex(b, n, st, contentX, contentY, contentW, specH, heightSet, &absNodes)
	default:
		segs := e.partition(n)
		if len(segs) == 1 && segs[0].block == nil {
			b.Lines = e.wrapLines(segs[0].inlines, st, contentX, contentY, contentW, childCBH)
			for _, ln := range b.Lines {
				if bottom := ln.Y + ln.H - contentY; bottom > contentH {
					contentH = bottom
				}
			}
		} else {
			cy := contentY
			prevMB := 0.0
			hasPrevBlock := false
			for _, seg := range segs {
				if seg.block != nil {
					cst := e.style(seg.block)
					if cst.Position == "absolute" || cst.Position == "fixed" {
						absNodes = append(absNodes, seg.block)
						continue
					}
					if cst.Clear == "left" || cst.Clear == "right" || cst.Clear == "both" {
						cy = e.nextFloatClearY(cy, cst.Clear)
					}
					if cst.Float == "left" || cst.Float == "right" {
						child := e.layoutBlock(seg.block, contentX, cy, contentW, childCBH)
						if child == nil {
							continue
						}
						fw := child.Margin[3] + child.W + child.Margin[1]
						fh := child.Margin[0] + child.H + child.Margin[2]
						fy, availL, availR := e.findFloatY(cy, fw, fh, contentX, contentX+contentW)
						fx := availL
						if cst.Float == "right" {
							fx = availR - fw
							if fx < availL {
								fx = availL
							}
						}
						shiftBox(child, fx+child.Margin[3]-child.X, fy+child.Margin[0]-child.Y)
						b.Children = append(b.Children, child)
						e.floats = append(e.floats, floatRect{
							side: cst.Float,
							x:    fx,
							y:    fy,
							w:    fw,
							h:    fh,
						})
						continue
					}
					childX, childW := contentX, contentW
					childIsBFC := cst.Overflow == "hidden" || cst.Display == "table" || cst.Display == "flex" || cst.Display == "grid"
					if childIsBFC && len(e.floats) > 0 {
						availL, availR := e.floatBoundsAt(cy, 1, contentX, contentX+contentW)
						if availR-availL < 40 && (availL > contentX || availR < contentX+contentW) {
							cy = e.nextFloatClearY(cy, "both")
						} else {
							childX = availL
							childW = availR - availL
						}
					}
					child := e.layoutBlock(seg.block, childX, cy, childW, childCBH)
					if child == nil {
						continue
					}
					if hasPrevBlock {
						if overlap := marginCollapseOverlap(prevMB, child.Margin[0]); overlap != 0 {
							shiftBox(child, 0, -overlap)
							cy -= overlap
						}
					}
					if child.Style != nil && child.Style.Display == "inline-block" && child.W < childW {
						switch st.TextAlign {
						case "right":
							shiftBox(child, childW-child.W, 0)
						case "center":
							shiftBox(child, (childW-child.W)/2, 0)
						}
					}
					b.Children = append(b.Children, child)
					cy += child.Margin[0] + child.H + child.Margin[2]
					prevMB = child.Margin[2]
					hasPrevBlock = true
					continue
				}
				lines := e.wrapLines(seg.inlines, st, contentX, cy, contentW, childCBH)
				if len(lines) == 0 {
					continue
				}
				var h float64
				for _, ln := range lines {
					if bottom := ln.Y + ln.H - cy; bottom > h {
						h = bottom
					}
				}
				anon := &Box{Anon: true, Style: st, X: contentX, Y: cy, W: contentW, H: h, ContentW: contentW, ContentH: h, Lines: lines}
				b.Children = append(b.Children, anon)
				cy += h
				prevMB = 0
				hasPrevBlock = false
			}
			contentH = cy - contentY
		}
	}
	if establishesBFC && len(e.floats) > 0 {
		for _, f := range e.floats {
			if bottom := f.y + f.h - contentY; bottom > contentH {
				contentH = bottom
			}
		}
	}

	natural := contentH
	if st.MinHeight.Unit != css.UnitAuto {
		if mh, ok := css.Resolve(st.MinHeight, font, cbH); ok {
			if st.BoxSizing == "border-box" {
				mh -= pad[0] + pad[2] + bw[0] + bw[2]
			}
			if mh > contentH {
				contentH = mh
			}
		}
	}
	if heightSet && specH > contentH {
		contentH = specH
	}
	// A button's content is in the middle of it. Flex and grid place their own.
	if n.Tag == "button" && contentH > natural && !strings.HasSuffix(st.Display, "flex") && !strings.HasSuffix(st.Display, "grid") {
		shiftBoxContents(b, 0, (contentH-natural)/2)
	}
	if st.MaxHeight.Unit != css.UnitAuto {
		if mh, ok := css.Resolve(st.MaxHeight, font, cbH); ok && mh >= 0 {
			if st.BoxSizing == "border-box" {
				mh -= pad[0] + pad[2] + bw[0] + bw[2]
			}
			if mh >= 0 && contentH > mh {
				contentH = mh
			}
		}
	}
	b.ContentH = contentH
	b.W = contentW + pad[1] + pad[3] + bw[1] + bw[3]
	b.H = contentH + pad[0] + pad[2] + bw[0] + bw[2]

	// Second pass: lay out absolute/fixed children now that containing block padding box is known.
	if len(absNodes) > 0 {
		cbAbsX, cbAbsY, cbAbsW, cbAbsH := e.posCB[0], e.posCB[1], e.posCB[2], e.posCB[3]
		if st.Position != "" && st.Position != "static" {
			cbAbsX = b.X + bw[3]
			cbAbsY = b.Y + bw[0]
			cbAbsW = b.W - bw[3] - bw[1]
			cbAbsH = b.H - bw[0] - bw[2]
			if cbAbsW < 0 {
				cbAbsW = 0
			}
			if cbAbsH < 0 {
				cbAbsH = 0
			}
		}
		for _, an := range absNodes {
			if pos := e.layoutPositioned(an, cbAbsX, cbAbsY, cbAbsW, cbAbsH); pos != nil {
				b.Children = append(b.Children, pos)
			}
		}
	}
	sortChildrenPaintOrder(b, n)

	if st.Position == "relative" {
		dx, dy := 0.0, 0.0
		if st.Left.Unit != css.UnitAuto {
			if v, ok := css.Resolve(st.Left, font, cbW); ok {
				dx = v
			}
		} else if st.Right.Unit != css.UnitAuto {
			if v, ok := css.Resolve(st.Right, font, cbW); ok {
				dx = -v
			}
		}
		if st.Top.Unit != css.UnitAuto {
			if v, ok := css.Resolve(st.Top, font, cbH); ok {
				dy = v
			}
		} else if st.Bottom.Unit != css.UnitAuto {
			if v, ok := css.Resolve(st.Bottom, font, cbH); ok {
				dy = -v
			}
		}
		if dx != 0 || dy != 0 {
			shiftBox(b, dx, dy)
		}
	}
	if st.Position != "absolute" && st.Position != "fixed" && st.Transform != "" && st.Transform != "none" {
		if tdx, tdy := evalTransformTranslate(st.Transform, font, b.W, b.H); tdx != 0 || tdy != 0 {
			shiftBox(b, tdx, tdy)
		}
	}
	return b
}

// evalTransformTranslate evaluates CSS transform translate/translateX/translateY/
// translate3d functions (respecting preceding scale factors, e.g.
// "scale(.75) translateY(-39px)").
func evalTransformTranslate(raw string, font, boxW, boxH float64) (dx, dy float64) {
	sx, sy := 1.0, 1.0
	s := strings.TrimSpace(raw)
	for len(s) > 0 {
		open := strings.IndexByte(s, '(')
		if open < 0 {
			break
		}
		close := strings.IndexByte(s[open+1:], ')')
		if close < 0 {
			break
		}
		fn := strings.ToLower(strings.TrimSpace(s[:open]))
		argStr := strings.TrimSpace(s[open+1 : open+1+close])
		s = strings.TrimSpace(s[open+1+close+1:])
		args := strings.Split(argStr, ",")
		parseArgLen := func(rawArg string, ref float64) (float64, bool) {
			a := strings.TrimSpace(rawArg)
			if a == "" {
				return 0, false
			}
			if strings.HasSuffix(a, "%") {
				if v, err := strconv.ParseFloat(strings.TrimSuffix(a, "%"), 64); err == nil {
					return ref * v / 100.0, true
				}
				return 0, false
			}
			if l, ok := css.ParseLength(a); ok {
				return css.Resolve(l, font, ref)
			}
			return 0, false
		}
		switch fn {
		case "scale":
			if len(args) >= 1 {
				if v, err := strconv.ParseFloat(strings.TrimSpace(args[0]), 64); err == nil {
					sx *= v
					if len(args) >= 2 {
						if vy, err := strconv.ParseFloat(strings.TrimSpace(args[1]), 64); err == nil {
							sy *= vy
						}
					} else {
						sy *= v
					}
				}
			}
		case "scalex":
			if len(args) >= 1 {
				if v, err := strconv.ParseFloat(strings.TrimSpace(args[0]), 64); err == nil {
					sx *= v
				}
			}
		case "scaley":
			if len(args) >= 1 {
				if v, err := strconv.ParseFloat(strings.TrimSpace(args[0]), 64); err == nil {
					sy *= v
				}
			}
		case "translatex":
			if len(args) >= 1 {
				if v, ok := parseArgLen(args[0], boxW); ok {
					dx += sx * v
				}
			}
		case "translatey":
			if len(args) >= 1 {
				if v, ok := parseArgLen(args[0], boxH); ok {
					dy += sy * v
				}
			}
		case "translate", "translate3d":
			if len(args) >= 1 {
				if v, ok := parseArgLen(args[0], boxW); ok {
					dx += sx * v
				}
			}
			if len(args) >= 2 {
				if v, ok := parseArgLen(args[1], boxH); ok {
					dy += sy * v
				}
			}
		}
	}
	return dx, dy
}

// sortChildrenPaintOrder orders b.Children in CSS 2.1 Appendix E painting order
// so forward painting and reverse HitTest respect z-index and DOM order even
// when absolute/fixed boxes are laid out in the second pass.
func sortChildrenPaintOrder(b *Box, parent *dom.Node) {
	if b == nil || len(b.Children) <= 1 {
		return
	}
	isFlexOrGrid := b.Style != nil && (b.Style.Display == "flex" || b.Style.Display == "inline-flex" || b.Style.Display == "grid" || b.Style.Display == "inline-grid")
	needsSort := false
	for _, c := range b.Children {
		if c != nil && c.Style != nil && (c.Style.Position != "" && c.Style.Position != "static" || c.Style.HasZIndex || maxDescendantZ(c) > 0) {
			needsSort = true
			break
		}
	}
	if !needsSort {
		return
	}
	domIdx := make(map[*dom.Node]int, len(parent.Children))
	if parent != nil {
		for i, ch := range parent.Children {
			domIdx[ch] = i
		}
	}
	type key struct {
		tier  int
		z     int
		order int
	}
	keys := make([]key, len(b.Children))
	for i, c := range b.Children {
		ord := i
		if c != nil && c.Node != nil {
			if idx, ok := domIdx[c.Node]; ok {
				ord = idx
			}
		} else if c != nil && len(c.Lines) > 0 && len(c.Lines[0].Runs) > 0 {
			for cur := c.Lines[0].Runs[0].Node; cur != nil && cur != parent; cur = cur.Parent {
				if idx, ok := domIdx[cur]; ok {
					ord = idx
					break
				}
			}
		}
		k := key{tier: 1, order: ord}
		if c != nil && c.Style != nil {
			pos := (c.Style.Position != "" && c.Style.Position != "static") || isFlexOrGrid
			if pos {
				if c.Style.HasZIndex && c.Style.ZIndex < 0 {
					k.tier = 0
					k.z = c.Style.ZIndex
				} else if c.Style.HasZIndex && c.Style.ZIndex > 0 {
					k.tier = 3
					k.z = c.Style.ZIndex
				} else if dz := maxDescendantZ(c); dz > 0 {
					k.tier = 3
					k.z = dz
				} else {
					k.tier = 2
				}
			} else if dz := maxDescendantZ(c); dz > 0 {
				k.tier = 3
				k.z = dz
			}
		}
		keys[i] = k
	}
	idx := make([]int, len(b.Children))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(i, j int) bool {
		a, d := keys[idx[i]], keys[idx[j]]
		if a.tier != d.tier {
			return a.tier < d.tier
		}
		if a.z != d.z {
			return a.z < d.z
		}
		return a.order < d.order
	})
	ordered := make([]*Box, len(b.Children))
	for i, orig := range idx {
		ordered[i] = b.Children[orig]
	}
	b.Children = ordered
}

// maxDescendantZ returns the highest explicit positive z-index among
// descendants of b that are not trapped inside a child stacking context.
func maxDescendantZ(b *Box) int {
	if b == nil {
		return 0
	}
	if b.Style != nil && b.Style.HasZIndex {
		// Explicit z-index establishes its own stacking context.
		return 0
	}
	best := 0
	for _, c := range b.Children {
		if c == nil {
			continue
		}
		if c.Style != nil && c.Style.HasZIndex && c.Style.ZIndex > best {
			best = c.Style.ZIndex
		}
		if d := maxDescendantZ(c); d > best {
			best = d
		}
	}
	return best
}

func (e *engine) layoutInput(b *Box, n *dom.Node, st *css.Style, contentX, contentY, contentW, specH float64, heightSet bool) float64 {
	inType := strings.ToLower(strings.TrimSpace(n.Get("type")))
	if n == e.focused {
		b.Focused = true
	}
	if n.Tag == "input" && (inType == "checkbox" || inType == "radio") {
		if b.ContentW > 16 && st.Width.Unit == css.UnitAuto {
			b.ContentW = 14
		}
		return 14
	}
	strutH, strutA, _ := e.strut(st)
	face := e.fonts.Face(st.FontFamily, st.FontSize, st.FontWeight, st.FontStyle == "italic")
	val := n.Get("value")
	isPlaceholder := false
	display := val
	col := st.Color
	isBtn := n.Tag == "input" && (inType == "submit" || inType == "button" || inType == "reset")
	if display == "" {
		if isBtn {
			if inType == "reset" {
				display = "Reset"
			} else {
				display = "Submit"
			}
		} else {
			display = n.Get("placeholder")
			isPlaceholder = true
			col = color.NRGBA{R: 0x75, G: 0x75, B: 0x75, A: 255} // Chromium's default
			if st.Placeholder != nil {
				col = st.Placeholder.Color
			}
		}
	} else if n.Tag == "input" && inType == "password" {
		display = strings.Repeat("•", utf8.RuneCountInString(val))
	}
	lineY := contentY
	if n.Tag == "input" && heightSet && specH > strutH {
		lineY = contentY + (specH-strutH)*0.5
	}
	caretOffset := 0.0
	lineX := contentX
	if display != "" && contentW > 0 {
		// Clip display text to fit inside contentW.
		var vis strings.Builder
		w := 0.0
		for _, r := range display {
			s := string(r)
			rw := face.Measure(s)
			if w+rw > contentW && w > 0 {
				break
			}
			vis.WriteRune(r)
			w += rw
		}
		if vis.Len() > 0 {
			if (isBtn || st.TextAlign == "center") && contentW > w {
				lineX = contentX + (contentW-w)*0.5
			}
			b.Lines = []Line{{
				Y:        lineY,
				H:        strutH,
				Baseline: lineY + strutA,
				Runs: []Run{{
					Text:  vis.String(),
					X:     lineX,
					W:     w,
					Face:  face,
					Color: col,
					Node:  n,
				}},
			}}
			if !isPlaceholder {
				caretOffset = w
			}
		}
	}
	if b.Focused {
		b.CaretX = lineX + caretOffset
		b.CaretY = lineY
		b.CaretH = strutH
	}
	if n.Tag == "textarea" {
		return strutH * 3
	}
	return strutH
}

func (e *engine) layoutPositioned(n *dom.Node, cbX, cbY, cbW, cbH float64) *Box {
	st := e.style(n)
	if st.Display == "none" || n.HasAttr("hidden") || n.HasAttr("popover") || (n.Tag == "dialog" && !n.HasAttr("open")) {
		return nil
	}
	baseX, baseY := cbX, cbY
	if st.Position == "fixed" {
		baseX, baseY = 0, 0
		vw, vh := css.Viewport()
		if vw > 0 {
			cbW = vw
		}
		if vh > 0 {
			cbH = vh
		}
	}
	var left, right, top, bottom float64
	hasL, hasR, hasT, hasB := false, false, false, false
	if st.Left.Unit != css.UnitAuto {
		if v, ok := css.Resolve(st.Left, st.FontSize, cbW); ok {
			left, hasL = v, true
		}
	}
	if st.Right.Unit != css.UnitAuto {
		if v, ok := css.Resolve(st.Right, st.FontSize, cbW); ok {
			right, hasR = v, true
		}
	}
	if st.Top.Unit != css.UnitAuto {
		if v, ok := css.Resolve(st.Top, st.FontSize, cbH); ok {
			top, hasT = v, true
		}
	}
	if st.Bottom.Unit != css.UnitAuto {
		if v, ok := css.Resolve(st.Bottom, st.FontSize, cbH); ok {
			bottom, hasB = v, true
		}
	}

	availW := cbW
	if st.Width.Unit == css.UnitAuto {
		if hasL && hasR {
			availW = cbW - left - right
			if availW < 0 {
				availW = 0
			}
		} else {
			ml, _ := marginUsed(st.Margin[3], st.FontSize, cbW)
			mr, _ := marginUsed(st.Margin[1], st.FontSize, cbW)
			iw := e.intrinsicBorderBoxWidth(n, cbW) + ml + mr
			if iw > 0 && iw < availW {
				availW = iw
			}
		}
	}
	availH := cbH
	if st.Height.Unit == css.UnitAuto && hasT && hasB && cbH >= 0 {
		availH = cbH - top - bottom
		if availH < 0 {
			availH = 0
		}
	}

	px, py := baseX, baseY
	if hasL {
		px = baseX + left
	}
	if hasT {
		py = baseY + top
	}
	child := e.layoutBlock(n, px, py, availW, availH)
	if child == nil {
		return nil
	}
	if st.Height.Unit == css.UnitAuto && hasT && hasB && availH > child.H {
		child.H = availH
	}
	dx, dy := 0.0, 0.0
	if !hasL && hasR {
		targetX := baseX + cbW - right - child.W
		dx = targetX - child.X
	}
	if !hasT && hasB && cbH >= 0 {
		targetY := baseY + cbH - bottom - child.H
		dy = targetY - child.Y
	}
	if dx != 0 || dy != 0 {
		shiftBox(child, dx, dy)
	}
	if st.Transform != "" && st.Transform != "none" {
		if tdx, tdy := evalTransformTranslate(st.Transform, st.FontSize, child.W, child.H); tdx != 0 || tdy != 0 {
			shiftBox(child, tdx, tdy)
		}
	}
	return child
}

func (e *engine) layoutGrid(b *Box, n *dom.Node, st *css.Style, contentX, contentY, contentW, specH float64, heightSet bool, absNodes *[]*dom.Node) float64 {
	var items []*dom.Node
	var collectGridItems func(parent *dom.Node)
	collectGridItems = func(parent *dom.Node) {
		for _, c := range e.composedChildren(parent) {
			if c.Type != dom.TypeElement {
				continue
			}
			cst := e.style(c)
			if cst.Display == "none" {
				continue
			}
			if cst.Display == "contents" {
				collectGridItems(c)
				continue
			}
			if cst.Position == "absolute" || cst.Position == "fixed" {
				*absNodes = append(*absNodes, c)
				continue
			}
			items = append(items, c)
		}
	}
	collectGridItems(n)
	if len(items) == 0 {
		return 0
	}
	rowGap := st.RowGap
	colGap := st.ColGap
	if st.GridTemplateAreas != "" {
		if h, ok := e.layoutGridAreas(b, st, items, contentX, contentY, contentW, rowGap, colGap); ok {
			return h
		}
	}
	colWidths := resolveGridCols(st.GridTemplateCols, contentW, colGap)
	ncols := len(colWidths)
	colX := make([]float64, ncols)
	cx := contentX
	for i, w := range colWidths {
		colX[i] = cx
		cx += w + colGap
	}

	type gridPlaced struct {
		node     *dom.Node
		st       *css.Style
		rowStart int
		rowSpan  int
		colStart int
		colSpan  int
		box      *Box
	}
	placed := make([]gridPlaced, 0, len(items))
	curRow := 0
	curCol := 0
	hasRowItems := false
	maxRow := 0
	for _, it := range items {
		ist := e.style(it)
		rStart, rSpan, hasExpRow, cStart, cSpan, hasExpCol := resolveGridItemPlacement(ist, ncols)
		if hasExpRow {
			if !hasExpCol {
				cStart = 0
				cSpan = 1
			}
		} else {
			if hasExpCol {
				if cStart < curCol && hasRowItems {
					curRow++
					curCol = 0
					hasRowItems = false
				}
				curCol = cStart
			} else if curCol+cSpan > ncols && hasRowItems {
				curRow++
				curCol = 0
				hasRowItems = false
			}
			rStart = curRow
			cStart = curCol
		}
		if rStart < 0 {
			rStart = 0
		}
		if rSpan < 1 {
			rSpan = 1
		}
		if cStart < 0 {
			cStart = 0
		}
		if cStart >= ncols {
			cStart = ncols - 1
		}
		if cStart+cSpan > ncols {
			cSpan = ncols - cStart
		}
		if cSpan < 1 {
			cSpan = 1
		}
		placed = append(placed, gridPlaced{
			node:     it,
			st:       ist,
			rowStart: rStart,
			rowSpan:  rSpan,
			colStart: cStart,
			colSpan:  cSpan,
		})
		if rStart+rSpan > maxRow {
			maxRow = rStart + rSpan
		}
		if !hasExpRow {
			hasRowItems = true
			curCol = cStart + cSpan
			if curCol >= ncols {
				curRow++
				curCol = 0
				hasRowItems = false
			}
		}
	}
	if maxRow < 1 {
		maxRow = 1
	}

	// Resolve explicit row track heights when grid-template-rows is set and
	// container height is definite (e.g. grid-template-rows: minmax(0, 1fr)).
	var explicitRowH []float64
	if st.GridTemplateRows != "" && heightSet && specH > 0 {
		explicitRowH = resolveGridCols(st.GridTemplateRows, specH, rowGap)
	}
	rowH := make([]float64, maxRow)
	for r := 0; r < maxRow; r++ {
		if r < len(explicitRowH) {
			rowH[r] = explicitRowH[r]
		}
	}

	// First pass: lay out items at provisional Y=contentY to determine row heights.
	for i := range placed {
		p := &placed[i]
		spanW := 0.0
		for c := p.colStart; c < p.colStart+p.colSpan; c++ {
			spanW += colWidths[c]
		}
		if p.colSpan > 1 {
			spanW += colGap * float64(p.colSpan-1)
		}

		// Inline-axis alignment: justify-self overrides justify-items; auto margins override both.
		ja := p.st.JustifySelf
		if ja == "" || ja == "auto" {
			ja = st.JustifyItems
		}
		if ja == "" {
			ja = "stretch"
		}
		autoML := p.st.Margin[3].Unit == css.UnitAuto
		autoMR := p.st.Margin[1].Unit == css.UnitAuto

		availW := spanW
		if p.st.Width.Unit == css.UnitAuto && (autoML || autoMR || ja != "stretch") {
			mL := 0.0
			if !autoML {
				mL, _ = css.Resolve(p.st.Margin[3], p.st.FontSize, spanW)
			}
			mR := 0.0
			if !autoMR {
				mR, _ = css.Resolve(p.st.Margin[1], p.st.FontSize, spanW)
			}
			intrW := e.intrinsicBorderBoxWidth(p.node, spanW)
			maxAvail := spanW - mL - mR
			if maxAvail < 0 {
				maxAvail = 0
			}
			if intrW > maxAvail {
				intrW = maxAvail
			}
			availW = intrW + mL + mR
		}

		itemCBH := -1.0
		if p.rowStart+p.rowSpan <= len(explicitRowH) {
			sumH := 0.0
			for r := p.rowStart; r < p.rowStart+p.rowSpan; r++ {
				sumH += explicitRowH[r]
			}
			if p.rowSpan > 1 {
				sumH += rowGap * float64(p.rowSpan-1)
			}
			itemCBH = sumH
		}

		child := e.layoutBlock(p.node, colX[p.colStart], contentY, availW, itemCBH)
		p.box = child
		if child != nil {
			// Apply inline-axis alignment (auto margins take precedence over justify-self/justify-items).
			totalW := child.Margin[3] + child.W + child.Margin[1]
			if freeX := spanW - totalW; freeX > 0 {
				dx := 0.0
				switch {
				case autoML && autoMR:
					dx = freeX / 2
				case autoML:
					dx = freeX
				case autoMR:
					dx = 0
				case ja == "center":
					dx = freeX / 2
				case ja == "flex-end" || ja == "end":
					dx = freeX
				}
				if dx != 0 {
					shiftBox(child, dx, 0)
				}
			}
			if p.rowSpan == 1 {
				if chH := child.Margin[0] + child.H + child.Margin[2]; chH > rowH[p.rowStart] {
					rowH[p.rowStart] = chH
				}
			}
		}
	}

	// Compute cumulative row Y positions.
	rowY := make([]float64, maxRow)
	cy := contentY
	for r := 0; r < maxRow; r++ {
		rowY[r] = cy
		cy += rowH[r]
		if r+1 < maxRow {
			cy += rowGap
		}
	}

	// Second pass: position items vertically in their row(s) with align-items / align-self / auto margins.
	for i := range placed {
		p := &placed[i]
		child := p.box
		if child == nil {
			continue
		}
		spanH := 0.0
		for r := p.rowStart; r < p.rowStart+p.rowSpan; r++ {
			spanH += rowH[r]
		}
		if p.rowSpan > 1 {
			spanH += rowGap * float64(p.rowSpan-1)
		}
		dy := rowY[p.rowStart] - contentY
		totalH := child.Margin[0] + child.H + child.Margin[2]
		if freeY := spanH - totalH; freeY > 0 {
			autoMT := p.st.Margin[0].Unit == css.UnitAuto
			autoMB := p.st.Margin[2].Unit == css.UnitAuto
			aa := p.st.AlignSelf
			if aa == "" || aa == "auto" {
				aa = st.AlignItems
			}
			switch {
			case autoMT && autoMB:
				dy += freeY / 2
			case autoMT:
				dy += freeY
			case autoMB:
				// margin-bottom: auto keeps item at start
			case aa == "center":
				dy += freeY / 2
			case aa == "flex-end" || aa == "end":
				dy += freeY
			}
		}
		if dy != 0 {
			shiftBox(child, 0, dy)
		}
		b.Children = append(b.Children, child)
	}
	return cy - contentY
}

// resolveGridItemPlacement parses explicit row/column placement from grid-area
// (numeric row/col syntax such as "1/1" or "1 / 1 / 2 / 3"), grid-row*, and grid-column*.
func resolveGridItemPlacement(st *css.Style, ncols int) (rowStart, rowSpan int, hasExpRow bool, colStart, colSpan int, hasExpCol bool) {
	colStart, colSpan, hasExpCol = resolveGridColPlacement(st, ncols)
	rowSpan = 1
	if st == nil {
		return 0, 1, false, colStart, colSpan, hasExpCol
	}
	rStartStr, rEndStr := st.GridRowStart, st.GridRowEnd
	if st.GridRow != "" {
		if a, b, ok := strings.Cut(st.GridRow, "/"); ok {
			if rStartStr == "" {
				rStartStr = strings.TrimSpace(a)
			}
			if rEndStr == "" {
				rEndStr = strings.TrimSpace(b)
			}
		} else if rStartStr == "" {
			rStartStr = strings.TrimSpace(st.GridRow)
		}
	}
	// Parse numeric grid-area shorthand: row-start / col-start [/ row-end [/ col-end]]
	if st.GridArea != "" && strings.Contains(st.GridArea, "/") {
		parts := strings.Split(st.GridArea, "/")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		if rStartStr == "" && len(parts) >= 1 {
			rStartStr = parts[0]
		}
		if !hasExpCol && len(parts) >= 2 {
			tmp := *st
			tmp.GridColumnStart = parts[1]
			if len(parts) >= 4 {
				tmp.GridColumnEnd = parts[3]
			}
			colStart, colSpan, hasExpCol = resolveGridColPlacement(&tmp, ncols)
		}
		if rEndStr == "" && len(parts) >= 3 {
			rEndStr = parts[2]
		}
	}
	if rStartStr != "" || rEndStr != "" {
		rs, sp, exp := resolveGridColPlacement(&css.Style{GridColumnStart: rStartStr, GridColumnEnd: rEndStr}, 1000)
		if exp {
			return rs, sp, true, colStart, colSpan, hasExpCol
		}
	}
	return 0, 1, false, colStart, colSpan, hasExpCol
}

// resolveGridColPlacement parses grid-column / grid-column-start / grid-column-end
// into a 0-based start column, column span (>=1), and whether start was explicit.
func resolveGridColPlacement(st *css.Style, ncols int) (startCol int, span int, explicitStart bool) {
	if st == nil || ncols <= 0 {
		return 0, 1, false
	}
	startStr, endStr := st.GridColumnStart, st.GridColumnEnd
	if st.GridColumn != "" {
		if a, b, ok := strings.Cut(st.GridColumn, "/"); ok {
			if startStr == "" {
				startStr = strings.TrimSpace(a)
			}
			if endStr == "" {
				endStr = strings.TrimSpace(b)
			}
		} else if startStr == "" {
			startStr = strings.TrimSpace(st.GridColumn)
		}
	}
	parseLine := func(s string) (line int, isSpan bool, ok bool) {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || s == "auto" {
			return 0, false, false
		}
		if strings.HasPrefix(s, "span") {
			rest := strings.TrimSpace(strings.TrimPrefix(s, "span"))
			if rest == "" {
				return 1, true, true
			}
			if v, vok := css.EvalCalcNumber(rest); vok && v >= 1 {
				return int(math.Round(v)), true, true
			}
			for _, f := range strings.Fields(rest) {
				if v, err := strconv.Atoi(f); err == nil && v > 0 {
					return v, true, true
				}
			}
			return 1, true, true
		}
		if v, vok := css.EvalCalcNumber(s); vok && int(math.Round(v)) != 0 {
			iv := int(math.Round(v))
			if iv < 0 {
				iv = ncols + 1 + iv + 1
			}
			return iv, false, true
		}
		// Numeric line (1-based positive or negative from end).
		for _, f := range strings.Fields(s) {
			if v, err := strconv.Atoi(f); err == nil && v != 0 {
				if v < 0 {
					v = ncols + 1 + v + 1
				}
				return v, false, true
			}
		}
		return 0, false, false
	}
	sLine, sSpan, sOK := parseLine(startStr)
	eLine, eSpan, eOK := parseLine(endStr)
	switch {
	case sOK && !sSpan && eOK && !eSpan:
		sc := max(sLine-1, 0)
		ec := min(eLine-1, ncols)
		if ec <= sc {
			return sc, 1, true
		}
		return sc, ec - sc, true
	case sOK && !sSpan && eOK && eSpan:
		return max(sLine-1, 0), max(eLine, 1), true
	case sOK && sSpan && eOK && !eSpan:
		ec := min(eLine-1, ncols)
		sp := max(sLine, 1)
		return max(ec-sp, 0), sp, true
	case sOK && sSpan:
		return 0, max(sLine, 1), false
	case sOK && !sSpan:
		return max(sLine-1, 0), 1, true
	case eOK && eSpan:
		return 0, max(eLine, 1), false
	default:
		return 0, 1, false
	}
}

// layoutGridAreas lays out grid items according to CSS grid-template-areas and grid-area.
func (e *engine) layoutGridAreas(b *Box, st *css.Style, items []*dom.Node, contentX, contentY, contentW, rowGap, colGap float64) (float64, bool) {
	var rows [][]string
	s := st.GridTemplateAreas
	for i := 0; i < len(s); i++ {
		if s[i] == '"' || s[i] == '\'' {
			q := s[i]
			j := i + 1
			for j < len(s) && s[j] != q {
				j++
			}
			if j < len(s) {
				toks := strings.Fields(s[i+1 : j])
				if len(toks) > 0 {
					rows = append(rows, toks)
				}
				i = j
			}
		}
	}
	if len(rows) == 0 {
		return 0, false
	}
	ncols := 0
	for _, r := range rows {
		if len(r) > ncols {
			ncols = len(r)
		}
	}
	if ncols == 0 {
		return 0, false
	}
	type areaRect struct {
		r0, c0, r1, c1 int
	}
	areas := map[string]areaRect{}
	for r, row := range rows {
		for c, name := range row {
			if name == "" || name == "." || strings.Trim(name, ".") == "" {
				continue
			}
			if cur, ok := areas[name]; ok {
				if r < cur.r0 {
					cur.r0 = r
				}
				if c < cur.c0 {
					cur.c0 = c
				}
				if r > cur.r1 {
					cur.r1 = r
				}
				if c > cur.c1 {
					cur.c1 = c
				}
				areas[name] = cur
			} else {
				areas[name] = areaRect{r0: r, c0: c, r1: r, c1: c}
			}
		}
	}
	if len(areas) == 0 {
		return 0, false
	}

	type placedItem struct {
		node *dom.Node
		rect areaRect
	}
	byRow := make([][]placedItem, len(rows))
	var unplaced []*dom.Node
	matchedAny := false
	intrColW := make([]float64, ncols)
	for _, it := range items {
		cst := e.style(it)
		areaName := strings.TrimSpace(cst.GridArea)
		if idx := strings.IndexByte(areaName, '/'); idx >= 0 {
			areaName = strings.TrimSpace(areaName[:idx])
		}
		if ar, ok := areas[areaName]; ok {
			byRow[ar.r0] = append(byRow[ar.r0], placedItem{node: it, rect: ar})
			matchedAny = true
			if ar.c0 == ar.c1 && ar.c0 < ncols {
				ml, _ := marginUsed(cst.Margin[3], cst.FontSize, contentW)
				mr, _ := marginUsed(cst.Margin[1], cst.FontSize, contentW)
				if iw := e.intrinsicBorderBoxWidth(it, contentW) + ml + mr; iw > intrColW[ar.c0] {
					intrColW[ar.c0] = iw
				}
			}
		} else {
			unplaced = append(unplaced, it)
		}
	}
	if !matchedAny {
		return 0, false
	}

	colWidths := resolveGridColsImpl(st.GridTemplateCols, contentW, colGap, true, intrColW)
	if len(colWidths) != ncols {
		w := (contentW - colGap*float64(ncols-1)) / float64(ncols)
		if w < 1 {
			w = 1
		}
		colWidths = make([]float64, ncols)
		for i := range colWidths {
			colWidths[i] = w
		}
	}
	colX := make([]float64, ncols)
	cx := contentX
	for i, w := range colWidths {
		colX[i] = cx
		cx += w + colGap
	}

	type laidItem struct {
		box    *Box
		rect   areaRect
		outerH float64
	}
	var laid []laidItem
	for r := 0; r < len(rows); r++ {
		for _, pi := range byRow[r] {
			w := 0.0
			for c := pi.rect.c0; c <= pi.rect.c1 && c < ncols; c++ {
				w += colWidths[c]
				if c > pi.rect.c0 {
					w += colGap
				}
			}
			child := e.layoutBlock(pi.node, colX[pi.rect.c0], 0, w, -1)
			if child == nil {
				continue
			}
			outerH := child.Margin[0] + child.H + child.Margin[2]
			laid = append(laid, laidItem{box: child, rect: pi.rect, outerH: outerH})
		}
	}

	rowH := make([]float64, len(rows))
	// Single-row items determine intrinsic row heights first.
	for _, li := range laid {
		if li.rect.r0 == li.rect.r1 && li.outerH > rowH[li.rect.r0] {
			rowH[li.rect.r0] = li.outerH
		}
	}
	// Multi-row spanning items only grow the last row they span if their height
	// exceeds the sum of the spanned rows and gaps.
	for _, li := range laid {
		if li.rect.r1 > li.rect.r0 {
			spanned := 0.0
			for r := li.rect.r0; r <= li.rect.r1 && r < len(rows); r++ {
				spanned += rowH[r]
				if r > li.rect.r0 && rowH[r-1] > 0 {
					spanned += rowGap
				}
			}
			if li.outerH > spanned && li.rect.r1 < len(rows) {
				rowH[li.rect.r1] += li.outerH - spanned
			}
		}
	}

	rowY := make([]float64, len(rows))
	cy := contentY
	for r := 0; r < len(rows); r++ {
		rowY[r] = cy
		if rowH[r] > 0 {
			cy += rowH[r]
			if r+1 < len(rows) {
				cy += rowGap
			}
		}
	}
	if len(rows) > 0 && rowH[len(rows)-1] == 0 && cy > contentY {
		cy -= rowGap
	}
	for _, li := range laid {
		dy := rowY[li.rect.r0]
		if li.rect.r0 == li.rect.r1 && li.outerH < rowH[li.rect.r0] {
			align := st.AlignItems
			if li.box.Style != nil && li.box.Style.AlignSelf != "" && li.box.Style.AlignSelf != "auto" {
				align = li.box.Style.AlignSelf
			}
			switch align {
			case "center":
				dy += (rowH[li.rect.r0] - li.outerH) / 2
			case "flex-end", "end":
				dy += rowH[li.rect.r0] - li.outerH
			}
		}
		shiftBox(li.box, 0, dy)
		b.Children = append(b.Children, li.box)
		if bottom := li.box.Y + li.box.H + li.box.Margin[2]; bottom > cy {
			cy = bottom
		}
	}
	for _, it := range unplaced {
		child := e.layoutBlock(it, contentX, cy, contentW, -1)
		if child != nil {
			b.Children = append(b.Children, child)
			cy += child.Margin[0] + child.H + child.Margin[2] + rowGap
		}
	}
	return cy - contentY, true
}

// resolveGridCols resolves CSS grid-template-columns into pixel widths.
// Supports repeat(auto-fill|auto-fit, minmax(Xpx, 1fr)), repeat(N, track),
// and explicit space-separated tracks (px, %, fr).
func resolveGridCols(tmpl string, contentW, colGap float64) []float64 {
	return resolveGridColsImpl(tmpl, contentW, colGap, false, nil)
}

func resolveGridColsImpl(tmpl string, contentW, colGap float64, keepAll bool, intrColW []float64) []float64 {
	tmpl = strings.TrimSpace(tmpl)
	if tmpl == "" || contentW <= 0 {
		return []float64{contentW}
	}
	low := strings.ToLower(tmpl)
	if strings.HasPrefix(low, "repeat(") && strings.HasSuffix(low, ")") {
		inner := strings.TrimSpace(tmpl[len("repeat(") : len(tmpl)-1])
		countStr, trackStr, ok := strings.Cut(inner, ",")
		if ok {
			countStr = strings.TrimSpace(strings.ToLower(countStr))
			trackStr = strings.TrimSpace(trackStr)
			if countStr == "auto-fill" || countStr == "auto-fit" {
				minPx := parseGridMinPx(trackStr, contentW)
				if minPx <= 0 {
					minPx = 200
				}
				cols := int(math.Floor((contentW + colGap) / (minPx + colGap)))
				if cols < 1 {
					cols = 1
				}
				w := (contentW - colGap*float64(cols-1)) / float64(cols)
				if w < 1 {
					w = 1
				}
				out := make([]float64, cols)
				for i := range out {
					out[i] = w
				}
				return out
			}
			if n, err := strconv.Atoi(countStr); err == nil && n > 0 {
				var w float64
				lowTrack := strings.ToLower(trackStr)
				if strings.HasSuffix(lowTrack, "fr") || strings.HasPrefix(lowTrack, "minmax(") {
					w = (contentW - colGap*float64(n-1)) / float64(n)
				} else if px, ok := parseGridPx(trackStr, contentW); ok {
					w = px
				} else {
					w = (contentW - colGap*float64(n-1)) / float64(n)
				}
				if w < 1 {
					w = 1
				}
				out := make([]float64, n)
				for i := range out {
					out[i] = w
				}
				return out
			}
		}
	}

	// Space-separated track list (e.g. "240px 1fr", "1fr 1fr 1fr").
	tracks := splitGridTracks(tmpl)
	if len(tracks) == 0 {
		return []float64{contentW}
	}
	widths := make([]float64, len(tracks))
	minWidths := make([]float64, len(tracks))
	shrinkable := make([]bool, len(tracks))
	frs := make([]float64, len(tracks))
	fixedSum := 0.0
	frSum := 0.0
	for i, tr := range tracks {
		lowTr := strings.ToLower(strings.TrimSpace(tr))
		if strings.HasSuffix(lowTr, "fr") {
			if f, err := strconv.ParseFloat(strings.TrimSuffix(lowTr, "fr"), 64); err == nil && f > 0 {
				frs[i] = f
				frSum += f
				continue
			}
		}
		if strings.HasPrefix(lowTr, "minmax(") && strings.HasSuffix(lowTr, ")") {
			inner := strings.TrimSpace(tr[len("minmax(") : len(tr)-1])
			minStr, maxStr, ok := splitMinMaxArgs(inner)
			if ok {
				maxLow := strings.ToLower(strings.TrimSpace(maxStr))
				if strings.HasSuffix(maxLow, "fr") {
					if f, err := strconv.ParseFloat(strings.TrimSuffix(maxLow, "fr"), 64); err == nil && f > 0 {
						frs[i] = f
						frSum += f
						continue
					}
				}
				if px, pxOK := parseGridPx(maxStr, contentW); pxOK {
					minPx := 0.0
					if mPx, mOK := parseGridPx(minStr, contentW); mOK {
						minPx = mPx
						if minPx > px {
							px = minPx
						}
					}
					widths[i] = px
					minWidths[i] = minPx
					shrinkable[i] = px > minPx
					fixedSum += px
					continue
				}
			}
			frs[i] = 1
			frSum += 1
			continue
		}
		if lowTr == "min-content" || lowTr == "max-content" || strings.HasPrefix(lowTr, "fit-content(") {
			// Intrinsic-only tracks (e.g. "minmax(0, 1fr) min-content") should not steal 1fr.
			if keepAll {
				w := 0.0
				if i < len(intrColW) && intrColW[i] > 0 {
					w = intrColW[i]
					if w > contentW*0.5 {
						w = contentW * 0.5
					}
				}
				widths[i] = w
				fixedSum += w
			} else {
				widths[i] = -1
			}
			continue
		}
		if px, ok := parseGridPx(tr, contentW); ok {
			widths[i] = px
			fixedSum += px
		} else {
			frs[i] = 1
			frSum += 1
		}
	}
	// If we have fr tracks alongside empty/intrinsic min-content tracks, collapse
	// trailing min-content tracks when grid-area placement isn't modeled so main
	// content spans the full container width instead of shifting into a narrow column.
	if frSum > 0 && !keepAll {
		var filtered []float64
		var filteredMin []float64
		var filteredShrink []bool
		var filteredFr []float64
		for i := range widths {
			if widths[i] < 0 {
				continue
			}
			filtered = append(filtered, widths[i])
			filteredMin = append(filteredMin, minWidths[i])
			filteredShrink = append(filteredShrink, shrinkable[i])
			filteredFr = append(filteredFr, frs[i])
		}
		if len(filtered) > 0 {
			widths = filtered
			minWidths = filteredMin
			shrinkable = filteredShrink
			frs = filteredFr
		}
	}
	gaps := colGap * float64(max(len(widths)-1, 0))
	avail := contentW - gaps - fixedSum
	// If fixed/minmax tracks exceed contentW, shrink minmax(min, max) tracks down toward min.
	if avail < 0 {
		excess := -avail
		slackTotal := 0.0
		for i := range widths {
			if shrinkable[i] && widths[i] > minWidths[i] {
				slackTotal += widths[i] - minWidths[i]
			}
		}
		if slackTotal > 0 {
			reduce := math.Min(excess, slackTotal)
			for i := range widths {
				if shrinkable[i] && widths[i] > minWidths[i] {
					slack := widths[i] - minWidths[i]
					widths[i] -= reduce * (slack / slackTotal)
				}
			}
			avail += reduce
		}
		if avail < 0 {
			avail = 0
		}
	}
	for i := range widths {
		if frs[i] > 0 && frSum > 0 {
			widths[i] = avail * (frs[i] / frSum)
		}
		if widths[i] < 0 {
			widths[i] = 0
		}
		if !keepAll && widths[i] < 1 {
			widths[i] = 1
		}
	}
	return widths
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

func parseGridMinPx(track string, contentW float64) float64 {
	low := strings.ToLower(strings.TrimSpace(track))
	if strings.HasPrefix(low, "minmax(") && strings.HasSuffix(low, ")") {
		inner := strings.TrimSpace(track[len("minmax(") : len(track)-1])
		first, _, _ := strings.Cut(inner, ",")
		if px, ok := parseGridPx(first, contentW); ok {
			return px
		}
	}
	if px, ok := parseGridPx(track, contentW); ok {
		return px
	}
	return 0
}

func parseGridPx(s string, contentW float64) (float64, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "0" {
		return 0, true
	}
	if strings.HasSuffix(s, "px") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "px"), 64)
		return v, err == nil && v >= 0
	}
	if strings.HasSuffix(s, "rem") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "rem"), 64)
		return v * css.RootFontSize, err == nil && v >= 0
	}
	if strings.HasSuffix(s, "em") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "em"), 64)
		return v * css.RootFontSize, err == nil && v >= 0
	}
	if strings.HasSuffix(s, "%") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		return v / 100.0 * contentW, err == nil && v >= 0
	}
	return 0, false
}

func splitGridTracks(s string) []string {
	var out []string
	depth := 0
	inBracket := false
	start := -1
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '[' {
			if start >= 0 && depth == 0 {
				out = append(out, s[start:i])
				start = -1
			}
			inBracket = true
			continue
		}
		if inBracket {
			if c == ']' {
				inBracket = false
			}
			continue
		}
		if c == '(' {
			depth++
		} else if c == ')' && depth > 0 {
			depth--
		}
		if depth == 0 && (c == ' ' || c == '\t' || c == '\n' || c == '\r') {
			if start >= 0 {
				out = append(out, s[start:i])
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	if start >= 0 && !inBracket {
		out = append(out, s[start:])
	}
	return out
}

// intrinsicBorderBoxWidth returns the preferred (max-content) border-box width
// of element n, used for shrink-to-fit sizing in flex items and positioned boxes.
func (e *engine) intrinsicBorderBoxWidth(n *dom.Node, cbW float64) float64 {
	if n == nil || n.Type != dom.TypeElement {
		return 0
	}
	key := intrKey{node: n, cbW: int64(math.Round(cbW * 4))}
	if v, ok := e.intrCache[key]; ok {
		return v
	}
	v := e.intrinsicBorderBoxWidthUncached(n, cbW)
	e.intrCache[key] = v
	return v
}

func (e *engine) intrinsicBorderBoxWidthUncached(n *dom.Node, cbW float64) float64 {
	st := e.style(n)
	if st.Display == "none" {
		return 0
	}
	pad := resolveSides(st.Padding, st.FontSize, cbW)
	bw := st.BorderWidth
	chrome := pad[1] + pad[3] + bw[1] + bw[3]

	clamp := func(total float64) float64 {
		if st.MaxWidth.Unit != css.UnitAuto {
			if mw, ok := css.Resolve(st.MaxWidth, st.FontSize, cbW); ok {
				if st.BoxSizing != "border-box" {
					mw += chrome
				}
				if total > mw {
					total = mw
				}
			}
		}
		if st.MinWidth.Unit != css.UnitAuto {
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

	// Per CSS Sizing L3, percentage widths behave as auto during intrinsic sizing.
	if st.Width.Unit != css.UnitAuto && st.Width.Unit != css.UnitPercent {
		if w, ok := css.Resolve(st.Width, st.FontSize, cbW); ok {
			if st.BoxSizing != "border-box" {
				w += chrome
			}
			return clamp(w)
		}
	}
	if repl, ok := e.replacedElem(n); ok {
		var sh float64
		hs := false
		if st.Height.Unit != css.UnitAuto && st.Height.Unit != css.UnitPercent {
			if v, vok := css.Resolve(st.Height, st.FontSize, 0); vok && v >= 0 {
				if st.BoxSizing == "border-box" {
					v = math.Max(0, v-pad[0]-pad[2]-bw[0]-bw[2])
				}
				sh, hs = v, true
			}
		}
		iw, ih := replacedSize(n, repl, 0, sh, false, hs)
		if st.MaxHeight.Unit != css.UnitAuto && st.MaxHeight.Unit != css.UnitPercent {
			if mh, mok := css.Resolve(st.MaxHeight, st.FontSize, 0); mok && mh >= 0 && ih > mh && ih > 0 {
				iw = iw * mh / ih
			}
		}
		if n.Tag == "svg" && !hs && n.Get("width") == "" && n.Get("height") == "" && cbW > 0 && iw > cbW {
			iw = cbW
		}
		return clamp(iw + chrome)
	}
	if (n.Tag == "input" || n.Tag == "textarea") && len(n.Children) == 0 {
		if n.Tag == "input" {
			if t := strings.ToLower(strings.TrimSpace(n.Get("type"))); t == "checkbox" || t == "radio" {
				return clamp(16)
			}
		}
		face := e.fonts.Face(st.FontFamily, st.FontSize, st.FontWeight, st.FontStyle == "italic")
		txt := n.Get("value")
		if txt == "" {
			txt = n.Get("placeholder")
		}
		w := math.Max(180, face.Measure(txt)+8)
		return clamp(w + chrome)
	}
	if st.Display == "flex" || st.Display == "inline-flex" {
		isCol := st.FlexDirection == "column" || st.FlexDirection == "column-reverse"
		var items []*dom.Node
		var collectIntrFlex func(parent *dom.Node)
		collectIntrFlex = func(parent *dom.Node) {
			for _, c := range e.composedChildren(parent) {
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
				} else if c.Type == dom.TypeText && strings.TrimSpace(c.Text) != "" {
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
				sum += st.ColGap
			}
		}
		return clamp(sum + chrome)
	}
	if st.Display == "grid" || st.Display == "inline-grid" {
		if gw, ok := e.intrinsicGridWidth(n, st, cbW); ok {
			return clamp(gw + chrome)
		}
	}

	segs := e.partition(n)
	maxW := 0.0
	line := 0.0 // floats stand side by side, with text beside them
	for _, seg := range segs {
		if seg.block != nil {
			cst := e.style(seg.block)
			if cst.Position == "absolute" || cst.Position == "fixed" {
				continue
			}
			ml, _ := marginUsed(cst.Margin[3], cst.FontSize, cbW)
			mr, _ := marginUsed(cst.Margin[1], cst.FontSize, cbW)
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
		line += e.intrinsicInlineWidth(seg.inlines, cbW)
		maxW = max(maxW, line)
	}
	return clamp(maxW + chrome)
}

func (e *engine) intrinsicGridWidth(n *dom.Node, st *css.Style, cbW float64) (float64, bool) {
	var items []*dom.Node
	var collect func(parent *dom.Node)
	collect = func(parent *dom.Node) {
		for _, c := range e.composedChildren(parent) {
			if c.Type != dom.TypeElement {
				continue
			}
			cst := e.style(c)
			if cst.Display == "none" || cst.Position == "absolute" || cst.Position == "fixed" {
				continue
			}
			if cst.Display == "contents" {
				collect(c)
				continue
			}
			items = append(items, c)
		}
	}
	collect(n)
	if len(items) == 0 {
		return 0, true
	}
	colGap := st.ColGap
	if colGap == 0 {
		colGap = st.Gap
	}
	if st.GridTemplateAreas != "" {
		var rows [][]string
		s := st.GridTemplateAreas
		for i := 0; i < len(s); i++ {
			if s[i] == '"' || s[i] == '\'' {
				q := s[i]
				j := i + 1
				for j < len(s) && s[j] != q {
					j++
				}
				if j < len(s) {
					if toks := strings.Fields(s[i+1 : j]); len(toks) > 0 {
						rows = append(rows, toks)
					}
					i = j
				}
			}
		}
		ncols := 0
		for _, r := range rows {
			if len(r) > ncols {
				ncols = len(r)
			}
		}
		if ncols > 0 {
			type span struct{ c0, c1 int }
			areas := map[string]span{}
			for _, row := range rows {
				for c, name := range row {
					if name == "" || strings.Trim(name, ".") == "" {
						continue
					}
					if cur, ok := areas[name]; ok {
						if c < cur.c0 {
							cur.c0 = c
						}
						if c > cur.c1 {
							cur.c1 = c
						}
						areas[name] = cur
					} else {
						areas[name] = span{c0: c, c1: c}
					}
				}
			}
			colMax := make([]float64, ncols)
			matchedAny := false
			for _, it := range items {
				cst := e.style(it)
				areaName := strings.TrimSpace(cst.GridArea)
				if idx := strings.IndexByte(areaName, '/'); idx >= 0 {
					areaName = strings.TrimSpace(areaName[:idx])
				}
				ar, ok := areas[areaName]
				if !ok || ar.c0 >= ncols {
					continue
				}
				matchedAny = true
				w := e.intrinsicItemWidth(it, st, cbW)
				if ar.c0 == ar.c1 {
					if w > colMax[ar.c0] {
						colMax[ar.c0] = w
					}
				}
			}
			if matchedAny {
				sum := 0.0
				nonEmpty := 0
				for _, cw := range colMax {
					if cw > 0 {
						sum += cw
						nonEmpty++
					}
				}
				if nonEmpty > 1 {
					sum += colGap * float64(nonEmpty-1)
				}
				return sum, true
			}
		}
	}
	if st.GridTemplateCols != "" {
		tracks := splitGridTracks(st.GridTemplateCols)
		ncols := len(tracks)
		if ncols > 1 {
			colMax := make([]float64, ncols)
			for i, it := range items {
				col := i % ncols
				if w := e.intrinsicItemWidth(it, st, cbW); w > colMax[col] {
					colMax[col] = w
				}
			}
			sum := 0.0
			nonEmpty := 0
			for _, cw := range colMax {
				if cw > 0 {
					sum += cw
					nonEmpty++
				}
			}
			if nonEmpty > 1 {
				sum += colGap * float64(nonEmpty-1)
			}
			return sum, true
		}
	}
	return 0, false
}

func (e *engine) intrinsicItemWidth(it *dom.Node, parentSt *css.Style, cbW float64) float64 {
	if it.Type == dom.TypeElement {
		cst := e.style(it)
		ml, _ := marginUsed(cst.Margin[3], cst.FontSize, cbW)
		mr, _ := marginUsed(cst.Margin[1], cst.FontSize, cbW)
		return e.intrinsicBorderBoxWidth(it, cbW) + ml + mr
	}
	return e.intrinsicInlineWidth([]*dom.Node{it}, cbW)
}

func (e *engine) intrinsicInlineWidth(nodes []*dom.Node, cbW float64) float64 {
	atoms := e.collect(nodes, cbW, -1, true)
	maxLine, cur := 0.0, 0.0
	hasNonSpace := false
	trailingSpace := 0.0
	flush := func() {
		w := cur - trailingSpace
		if w > maxLine {
			maxLine = w
		}
		cur, trailingSpace, hasNonSpace = 0, 0, false
	}
	for _, a := range atoms {
		switch a.kind {
		case atomBreak:
			flush()
		case atomSpace:
			if !hasNonSpace {
				continue
			}
			cur += a.advance
			trailingSpace += a.advance
		case atomWord:
			hasNonSpace = true
			trailingSpace = 0
			cur += a.advance
		case atomImage, atomBox:
			hasNonSpace = true
			trailingSpace = 0
			cur += a.w
		}
	}
	flush()
	// Add tiny ceil slack so wrapped text never breaks unnecessarily on float rounding.
	return math.Ceil(maxLine)
}

func (e *engine) layoutFlex(b *Box, n *dom.Node, st *css.Style, contentX, contentY, contentW, specH float64, heightSet bool, absNodes *[]*dom.Node) float64 {
	var items []*dom.Node
	var collectFlexItems func(parent *dom.Node)
	collectFlexItems = func(parent *dom.Node) {
		for _, c := range e.composedChildren(parent) {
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
			} else if c.Type == dom.TypeText && strings.TrimSpace(c.Text) != "" {
				items = append(items, c)
			}
		}
	}
	collectFlexItems(n)
	if len(items) == 0 {
		return 0
	}
	isCol := st.FlexDirection == "column" || st.FlexDirection == "column-reverse"
	gap := st.ColGap
	if isCol {
		gap = st.RowGap
	}
	if gap == 0 {
		gap = st.Gap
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
	if st.FlexDirection == "row-reverse" || st.FlexDirection == "column-reverse" {
		for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
			items[i], items[j] = items[j], items[i]
		}
	}

	if isCol {
		cy := contentY
		var boxes []*Box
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
					}
				}
				itemCBH := -1.0
				if heightSet {
					itemCBH = specH
				}
				child = e.layoutBlock(it, contentX, cy, itemCBW, itemCBH)
			} else {
				itemW := contentW
				if st.AlignItems != "stretch" {
					if iw := e.intrinsicInlineWidth([]*dom.Node{it}, contentW); iw > 0 && iw < itemW {
						itemW = iw
					}
				}
				lines := e.wrapLines([]*dom.Node{it}, st, contentX, cy, itemW, -1)
				if len(lines) > 0 {
					h := lines[len(lines)-1].Y + lines[len(lines)-1].H - cy
					child = &Box{Anon: true, Style: st, X: contentX, Y: cy, W: itemW, H: h, ContentW: itemW, ContentH: h, Lines: lines}
				}
			}
			if child == nil {
				continue
			}
			mlAuto := child.Style != nil && child.Style.Margin[3].Unit == css.UnitAuto
			mrAuto := child.Style != nil && child.Style.Margin[1].Unit == css.UnitAuto
			if (mlAuto || mrAuto) && child.W < contentW {
				switch {
				case mlAuto && mrAuto:
					shiftBox(child, (contentW-child.W)/2-(child.X-contentX), 0)
				case mlAuto:
					shiftBox(child, contentW-child.W-(child.X-contentX), 0)
				}
			} else {
				align := st.AlignItems
				if child.Style != nil && child.Style.AlignSelf != "" && child.Style.AlignSelf != "auto" {
					align = child.Style.AlignSelf
				}
				switch align {
				case "center":
					if child.W < contentW {
						shiftBox(child, (contentW-child.W)/2-(child.X-contentX), 0)
					}
				case "flex-end":
					if child.W < contentW {
						shiftBox(child, contentW-child.W-(child.X-contentX), 0)
					}
				}
			}
			boxes = append(boxes, child)
			b.Children = append(b.Children, child)
			cy += child.Margin[0] + child.H + child.Margin[2]
			if idx+1 < len(items) {
				cy += gap
			}
		}
		usedH := cy - contentY
		availH := 0.0
		if heightSet && specH > availH {
			availH = specH
		}
		if st.MinHeight.Unit != css.UnitAuto {
			if mh, ok := css.Resolve(st.MinHeight, st.FontSize, e.posCB[3]); ok {
				if st.BoxSizing == "border-box" {
					mh -= b.Pad[0] + b.Pad[2] + b.BorderW[0] + b.BorderW[2]
				}
				if mh > availH {
					availH = mh
				}
			}
		}
		if availH > usedH && len(boxes) > 0 {
			extra := availH - usedH
			totalGrow := 0.0
			for _, ch := range boxes {
				if ch.Style != nil && ch.Style.FlexGrow > 0 {
					totalGrow += ch.Style.FlexGrow
				}
			}
			if totalGrow > 0 {
				dy := 0.0
				for _, ch := range boxes {
					if dy != 0 {
						shiftBox(ch, 0, dy)
					}
					if ch.Style != nil && ch.Style.FlexGrow > 0 {
						add := extra * (ch.Style.FlexGrow / totalGrow)
						newH := ch.H + add
						if ch.Node != nil && (ch.Style.Display == "flex" || ch.Style.Display == "inline-flex") {
							savedH := ch.Style.Height
							ch.Style.Height = css.Length{Unit: css.UnitPx, Value: newH}
							if ch.Style.BoxSizing != "border-box" {
								ch.Style.Height.Value = newH - ch.Pad[0] - ch.Pad[2] - ch.BorderW[0] - ch.BorderW[2]
								if ch.Style.Height.Value < 0 {
									ch.Style.Height.Value = 0
								}
							}
							relayed := e.layoutBlock(ch.Node, ch.X-ch.Margin[3], ch.Y-ch.Margin[0], ch.W+ch.Margin[1]+ch.Margin[3], newH)
							ch.Style.Height = savedH
							if relayed != nil {
								*ch = *relayed
							} else {
								ch.H = newH
								ch.ContentH += add
							}
						} else {
							ch.H = newH
							ch.ContentH += add
						}
						dy += add
					}
				}
				usedH = availH
			} else {
				autoVert := 0
				for _, ch := range boxes {
					if ch.Style != nil {
						if ch.Style.Margin[0].Unit == css.UnitAuto {
							autoVert++
						}
						if ch.Style.Margin[2].Unit == css.UnitAuto {
							autoVert++
						}
					}
				}
				if autoVert > 0 {
					each := extra / float64(autoVert)
					dy := 0.0
					for _, ch := range boxes {
						if ch.Style != nil && ch.Style.Margin[0].Unit == css.UnitAuto {
							dy += each
							ch.Margin[0] += each
						}
						if dy != 0 {
							shiftBox(ch, 0, dy)
						}
						if ch.Style != nil && ch.Style.Margin[2].Unit == css.UnitAuto {
							dy += each
							ch.Margin[2] += each
						}
					}
					usedH = availH
				} else {
					switch st.JustifyContent {
					case "center":
						for _, ch := range boxes {
							shiftBox(ch, 0, extra/2)
						}
					case "flex-end":
						for _, ch := range boxes {
							shiftBox(ch, 0, extra)
						}
					case "space-between":
						if len(boxes) > 1 {
							step := extra / float64(len(boxes)-1)
							for i, ch := range boxes {
								shiftBox(ch, 0, step*float64(i))
							}
						}
					}
				}
			}
		}
		return usedH
	}

	// Row flexbox layout: compute hypothetical main sizes (flex-basis -> width -> intrinsic),
	// split into flex lines when flex-wrap is wrap/wrap-reverse, then resolve each line.
	hypoW := make([]float64, len(items))
	hasSpecBase := make([]bool, len(items))
	grows := make([]float64, len(items))
	shrinks := make([]float64, len(items))
	for i := range shrinks {
		shrinks[i] = 1
	}
	for i, it := range items {
		if it.Type == dom.TypeElement {
			cst := e.style(it)
			grows[i] = cst.FlexGrow
			shrinks[i] = cst.FlexShrink
			pad := resolveSides(cst.Padding, cst.FontSize, contentW)
			bw := cst.BorderWidth
			ml, _ := marginUsed(cst.Margin[3], cst.FontSize, contentW)
			mr, _ := marginUsed(cst.Margin[1], cst.FontSize, contentW)
			mainLen := cst.FlexBasis
			if mainLen.Unit == css.UnitAuto {
				mainLen = cst.Width
			}
			if mainLen.Unit != css.UnitAuto {
				if w, ok := css.Resolve(mainLen, cst.FontSize, contentW); ok {
					if cst.BoxSizing != "border-box" {
						w += pad[1] + pad[3] + bw[1] + bw[3]
					}
					w += ml + mr
					if cst.MaxWidth.Unit != css.UnitAuto {
						if mw, ok := css.Resolve(cst.MaxWidth, cst.FontSize, contentW); ok {
							if cst.BoxSizing != "border-box" {
								mw += pad[1] + pad[3] + bw[1] + bw[3]
							}
							mw += ml + mr
							if mw >= 0 && w > mw {
								w = mw
							}
						}
					}
					hypoW[i] = w
					hasSpecBase[i] = true
					continue
				}
			}
			iw := e.intrinsicBorderBoxWidth(it, contentW) + ml + mr
			if iw > contentW {
				iw = contentW
			}
			hypoW[i] = iw
			continue
		}
		iw := e.intrinsicInlineWidth([]*dom.Node{it}, contentW)
		if iw > contentW {
			iw = contentW
		}
		hypoW[i] = iw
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
			w := hypoW[i]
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

	rowGap := st.RowGap
	if rowGap == 0 {
		rowGap = st.Gap
	}
	cy := contentY
	for li, fl := range lines {
		lineItems := items[fl.start:fl.end]
		nItems := len(lineItems)
		totalGap := gap * float64(max(nItems-1, 0))
		availW := contentW - totalGap
		if availW < 0 {
			availW = 0
		}
		baseW := make([]float64, nItems)
		totalFixed := 0.0
		totalGrow := 0.0
		for i := 0; i < nItems; i++ {
			gi := fl.start + i
			baseW[i] = hypoW[gi]
			totalFixed += baseW[i]
			totalGrow += grows[gi]
		}
		if totalFixed > availW && totalFixed > 0 {
			overflow := totalFixed - availW
			totalScaledShrink := 0.0
			for i := 0; i < nItems; i++ {
				gi := fl.start + i
				if shrinks[gi] > 0 && baseW[i] > 0 {
					totalScaledShrink += shrinks[gi] * baseW[i]
				}
			}
			if totalScaledShrink > 0 {
				newTotal := 0.0
				for i := 0; i < nItems; i++ {
					gi := fl.start + i
					if shrinks[gi] > 0 && baseW[i] > 0 {
						delta := overflow * (shrinks[gi] * baseW[i] / totalScaledShrink)
						baseW[i] -= delta
						if baseW[i] < 0 {
							baseW[i] = 0
						}
					}
					newTotal += baseW[i]
				}
				totalFixed = newTotal
			}
		}
		remaining := availW - totalFixed
		if remaining < 0 {
			remaining = 0
		}
		for i := 0; i < nItems; i++ {
			gi := fl.start + i
			if totalGrow > 0 && grows[gi] > 0 {
				baseW[i] += remaining * (grows[gi] / totalGrow)
				// Respect max-width when distributing flex-grow.
				if it := lineItems[i]; it.Type == dom.TypeElement {
					cst := e.style(it)
					if cst.MaxWidth.Unit != css.UnitAuto {
						if mw, ok := css.Resolve(cst.MaxWidth, cst.FontSize, contentW); ok {
							pad := resolveSides(cst.Padding, cst.FontSize, contentW)
							ml, _ := marginUsed(cst.Margin[3], cst.FontSize, contentW)
							mr, _ := marginUsed(cst.Margin[1], cst.FontSize, contentW)
							if cst.BoxSizing != "border-box" {
								mw += pad[1] + pad[3] + cst.BorderWidth[1] + cst.BorderWidth[3]
							}
							mw += ml + mr
							if mw >= 0 && baseW[i] > mw {
								baseW[i] = mw
							}
						}
					}
				}
			}
			if baseW[i] < 1 {
				baseW[i] = 1
			}
		}

		cx := contentX
		maxH := 0.0
		var boxes []*Box
		for i, it := range lineItems {
			var child *Box
			if it.Type == dom.TypeElement {
				child = e.layoutFlexItem(it, cx, cy, baseW[i])
			} else {
				wrapped := e.wrapLines([]*dom.Node{it}, st, cx, cy, baseW[i], -1)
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
		usedW := cx - contentX
		extraW := contentW - usedW
		if extraW > 0 && len(boxes) > 0 {
			autoHoriz := 0
			for _, ch := range boxes {
				if ch.Style != nil {
					if ch.Style.Margin[3].Unit == css.UnitAuto {
						autoHoriz++
					}
					if ch.Style.Margin[1].Unit == css.UnitAuto {
						autoHoriz++
					}
				}
			}
			if autoHoriz > 0 {
				each := extraW / float64(autoHoriz)
				dx := 0.0
				for _, ch := range boxes {
					if ch.Style != nil && ch.Style.Margin[3].Unit == css.UnitAuto {
						dx += each
						ch.Margin[3] += each
					}
					if dx != 0 {
						shiftBox(ch, dx, 0)
					}
					if ch.Style != nil && ch.Style.Margin[1].Unit == css.UnitAuto {
						dx += each
						ch.Margin[1] += each
					}
				}
			} else {
				switch st.JustifyContent {
				case "center":
					for _, ch := range boxes {
						shiftBox(ch, extraW/2, 0)
					}
				case "flex-end":
					for _, ch := range boxes {
						shiftBox(ch, extraW, 0)
					}
				case "space-between":
					if len(boxes) > 1 {
						step := extraW / float64(len(boxes)-1)
						for i, ch := range boxes {
							shiftBox(ch, step*float64(i), 0)
						}
					}
				case "space-around":
					step := extraW / float64(len(boxes))
					for i, ch := range boxes {
						shiftBox(ch, step*(float64(i)+0.5), 0)
					}
				}
			}
		}
		crossH := maxH
		if len(lines) == 1 && heightSet && specH > crossH {
			crossH = specH
		}
		for _, ch := range boxes {
			mtAuto := ch.Style != nil && ch.Style.Margin[0].Unit == css.UnitAuto
			mbAuto := ch.Style != nil && ch.Style.Margin[2].Unit == css.UnitAuto
			if (mtAuto || mbAuto) && ch.H < crossH {
				switch {
				case mtAuto && mbAuto:
					shiftBox(ch, 0, (crossH-ch.H)/2)
				case mtAuto:
					shiftBox(ch, 0, crossH-ch.H)
				}
				continue
			}
			align := st.AlignItems
			if ch.Style != nil && ch.Style.AlignSelf != "" && ch.Style.AlignSelf != "auto" {
				align = ch.Style.AlignSelf
			}
			switch align {
			case "stretch", "":
				if ch.Style == nil || ch.Style.Height.Unit == css.UnitAuto {
					targetH := crossH - ch.Margin[0] - ch.Margin[2]
					if targetH > ch.H {
						delta := targetH - ch.H
						ch.H = targetH
						ch.ContentH += delta
					}
				}
			case "center":
				if ch.H < crossH {
					shiftBox(ch, 0, (crossH-ch.H)/2)
				}
			case "flex-end":
				if ch.H < crossH {
					shiftBox(ch, 0, crossH-ch.H)
				}
			}
		}
		cy += maxH
		if li+1 < len(lines) {
			cy += rowGap
		}
	}
	_ = hasSpecBase
	return cy - contentY
}

// layoutFlexItem lays out a row flex item at its already-resolved flex outer
// width so percentage width/max-width (e.g. flex-basis: 50%; max-width: 50%)
// are not re-applied a second time against the item's own slot width.
func (e *engine) layoutFlexItem(n *dom.Node, x, y, slotW float64) *Box {
	st := e.style(n)
	if st != nil && (st.Width.Unit == css.UnitPercent || st.MaxWidth.Unit == css.UnitPercent || st.FlexBasis.Unit != css.UnitAuto) {
		orig := e.styles[n]
		cp := *st
		if cp.Width.Unit == css.UnitPercent {
			cp.Width = css.Length{Unit: css.UnitAuto}
		}
		if cp.MaxWidth.Unit == css.UnitPercent {
			cp.MaxWidth = css.Length{Unit: css.UnitAuto}
		}
		e.styles[n] = &cp
		box := e.layoutBlock(n, x, y, slotW, -1)
		if orig != nil {
			e.styles[n] = orig
		} else {
			delete(e.styles, n)
		}
		return box
	}
	return e.layoutBlock(n, x, y, slotW, -1)
}

func marginCollapseOverlap(mb, mt float64) float64 {
	var collapsed float64
	switch {
	case mb >= 0 && mt >= 0:
		collapsed = math.Max(mb, mt)
	case mb <= 0 && mt <= 0:
		collapsed = math.Min(mb, mt)
	default:
		collapsed = mb + mt
	}
	return (mb + mt) - collapsed
}

func shiftBoxContents(b *Box, dx, dy float64) {
	if b == nil || (dx == 0 && dy == 0) {
		return
	}
	if b.Focused {
		b.CaretX += dx
		b.CaretY += dy
	}
	for i := range b.Lines {
		b.Lines[i].Y += dy
		b.Lines[i].Baseline += dy
		for j := range b.Lines[i].Runs {
			b.Lines[i].Runs[j].X += dx
			if b.Lines[i].Runs[j].Box != nil {
				shiftBox(b.Lines[i].Runs[j].Box, dx, dy)
			}
		}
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
	if b.Focused {
		b.CaretX += dx
		b.CaretY += dy
	}
	for i := range b.Lines {
		b.Lines[i].Y += dy
		b.Lines[i].Baseline += dy
		for j := range b.Lines[i].Runs {
			b.Lines[i].Runs[j].X += dx
			if b.Lines[i].Runs[j].Box != nil {
				shiftBox(b.Lines[i].Runs[j].Box, dx, dy)
			}
		}
	}
	for _, c := range b.Children {
		shiftBox(c, dx, dy)
	}
}

// layoutTable implements basic CSS table layout (<thead>, <tbody>, <tfoot>, <tr>, <td>, <th>)
// with colspan support, explicit cell widths, and equal-height row cells.
func (e *engine) layoutTable(b *Box, n *dom.Node, st *css.Style, contentX, contentY, contentW float64, absNodes *[]*dom.Node) float64 {
	var rows []*dom.Node
	var collectRows func(parent *dom.Node)
	collectRows = func(parent *dom.Node) {
		for _, ch := range parent.Children {
			if ch.Type != dom.TypeElement {
				continue
			}
			cst := e.style(ch)
			if cst.Display == "none" {
				continue
			}
			if cst.Position == "absolute" || cst.Position == "fixed" {
				*absNodes = append(*absNodes, ch)
				continue
			}
			switch ch.Tag {
			case "tr":
				rows = append(rows, ch)
			case "thead", "tbody", "tfoot":
				collectRows(ch)
			default:
				if cst.Display == "table-row" {
					rows = append(rows, ch)
				} else if cst.Display == "table-row-group" || cst.Display == "table-header-group" || cst.Display == "table-footer-group" {
					collectRows(ch)
				}
			}
		}
	}
	collectRows(n)
	if len(rows) == 0 {
		return 0
	}

	type cellItem struct {
		node    *dom.Node
		colSpan int
	}
	grid := make([][]cellItem, len(rows))
	maxCols := 0
	for ri, tr := range rows {
		colCount := 0
		for _, ch := range tr.Children {
			if ch.Type != dom.TypeElement {
				continue
			}
			cst := e.style(ch)
			if cst.Display == "none" {
				continue
			}
			if ch.Tag == "td" || ch.Tag == "th" || cst.Display == "table-cell" {
				span := 1
				if cs := strings.TrimSpace(ch.Get("colspan")); cs != "" {
					if v, err := strconv.Atoi(cs); err == nil && v > 1 && v <= 64 {
						span = v
					}
				}
				grid[ri] = append(grid[ri], cellItem{node: ch, colSpan: span})
				colCount += span
			}
		}
		if colCount > maxCols {
			maxCols = colCount
		}
	}
	if maxCols == 0 {
		return 0
	}

	// Determine column widths: respect explicit single-column widths, shrink-wrap
	// narrow intrinsic columns (e.g. rank numbers or icon cells), and distribute
	// remaining width proportionally across wider columns.
	colW := make([]float64, maxCols)
	fixed := make([]bool, maxCols)
	pctFixed := make([]bool, maxCols)
	usedW := 0.0
	fixedCount := 0
	for _, row := range grid {
		col := 0
		for _, item := range row {
			if item.colSpan == 1 && col < maxCols && !fixed[col] {
				cst := e.style(item.node)
				if cst.Width.Unit != css.UnitAuto {
					if w, ok := css.Resolve(cst.Width, cst.FontSize, contentW); ok && w > 0 {
						if cst.BoxSizing != "border-box" {
							pr, _ := css.Resolve(cst.Padding[1], cst.FontSize, contentW)
							pl, _ := css.Resolve(cst.Padding[3], cst.FontSize, contentW)
							w += pr + pl + cst.BorderWidth[1] + cst.BorderWidth[3]
						}
						colW[col] = w
						fixed[col] = true
						pctFixed[col] = cst.Width.Unit == css.UnitPercent
						usedW += w
						fixedCount++
					}
				}
			}
			col += item.colSpan
		}
	}
	if remCols := maxCols - fixedCount; remCols > 0 {
		// Measure intrinsic max text/image width for unfixed columns.
		prefW := make([]float64, maxCols)
		for _, row := range grid {
			col := 0
			for _, item := range row {
				if item.colSpan == 1 && col < maxCols && !fixed[col] {
					cst := e.style(item.node)
					pr, _ := css.Resolve(cst.Padding[1], cst.FontSize, contentW)
					pl, _ := css.Resolve(cst.Padding[3], cst.FontSize, contentW)
					pad := pr + pl + cst.BorderWidth[1] + cst.BorderWidth[3] + 2
					txt := strings.TrimSpace(item.node.TextContent())
					face := e.fonts.Face(cst.FontFamily, cst.FontSize, cst.FontWeight, cst.FontStyle == "italic")
					w := pad
					if txt != "" {
						w += face.Measure(txt)
					} else if cw := e.intrinsicCellContentW(item.node, contentW); cw > 0 {
						w += cw
					} else {
						w += 10
					}
					if w > prefW[col] {
						prefW[col] = w
					}
				}
				col += item.colSpan
			}
		}
		// When percentage-width columns (e.g. width:100% on td.mbox-text) already
		// consume contentW, give unfixed columns their intrinsic width and shrink
		// the percentage column(s) to absorb the difference instead of splitting 50/50.
		if usedW >= contentW-1 {
			pctSum := 0.0
			for i := 0; i < maxCols; i++ {
				if pctFixed[i] {
					pctSum += colW[i]
				}
			}
			if pctSum > 0 {
				unfixedSum := 0.0
				for i := 0; i < maxCols; i++ {
					if !fixed[i] {
						w := prefW[i]
						if w < 16 {
							w = 16
						}
						if maxCap := contentW * 0.5; w > maxCap && maxCap > 16 {
							w = maxCap
						}
						colW[i] = w
						fixed[i] = true
						usedW += w
						unfixedSum += w
						fixedCount++
					}
				}
				excess := usedW - contentW
				if excess > 0 && pctSum > 0 {
					for i := 0; i < maxCols; i++ {
						if pctFixed[i] {
							cut := excess * (colW[i] / pctSum)
							if colW[i]-cut < 20 {
								cut = math.Max(0, colW[i]-20)
							}
							colW[i] -= cut
							usedW -= cut
						}
					}
				}
				_ = unfixedSum
			}
		}
		if remLeft := maxCols - fixedCount; remLeft > 0 {
			equalShare := (contentW - usedW) / float64(remLeft)
			if equalShare < 20 {
				equalShare = contentW / float64(maxCols)
			}
			// Lock any column whose natural content fits comfortably inside an equal share,
			// as long as at least one flexible column remains to absorb extra width.
			flexCols := 0
			for i := 0; i < maxCols; i++ {
				if !fixed[i] && prefW[i] >= equalShare {
					flexCols++
				}
			}
			if flexCols > 0 {
				for i := 0; i < maxCols; i++ {
					if !fixed[i] && prefW[i] > 0 && prefW[i] < equalShare {
						w := prefW[i]
						if w < 16 {
							w = 16
						}
						colW[i] = w
						fixed[i] = true
						usedW += w
						fixedCount++
					}
				}
			}
			if rem := maxCols - fixedCount; rem > 0 {
				remW := contentW - usedW
				if remW < float64(rem)*20 {
					remW = contentW / float64(maxCols) * float64(rem)
				}
				each := remW / float64(rem)
				for i := 0; i < maxCols; i++ {
					if !fixed[i] {
						colW[i] = each
					}
				}
			}
		}
	}
	totalW := 0.0
	for _, w := range colW {
		totalW += w
	}
	if totalW > contentW && totalW > 0 {
		scale := contentW / totalW
		for i := range colW {
			colW[i] *= scale
		}
	}

	cy := contentY
	for ri, row := range grid {
		cx := contentX
		col := 0
		rowBoxes := make([]*Box, 0, len(row))
		rowH := 0.0
		if ri < len(rows) {
			trSt := e.style(rows[ri])
			if trSt.Height.Unit != css.UnitAuto {
				if h, ok := css.Resolve(trSt.Height, trSt.FontSize, -1); ok && h > rowH {
					rowH = h
				}
			}
			if trSt.MinHeight.Unit != css.UnitAuto {
				if mh, ok := css.Resolve(trSt.MinHeight, trSt.FontSize, -1); ok && mh > rowH {
					rowH = mh
				}
			}
		}
		for _, item := range row {
			cellW := 0.0
			for k := 0; k < item.colSpan && col+k < maxCols; k++ {
				cellW += colW[col+k]
			}
			if cellW <= 0 {
				cellW = contentW / float64(maxCols)
			}
			cb := e.layoutBlock(item.node, cx, cy, cellW, -1)
			if cb != nil {
				cb.W = cellW
				if cb.H > rowH {
					rowH = cb.H
				}
				rowBoxes = append(rowBoxes, cb)
			}
			cx += cellW
			col += item.colSpan
		}
		for _, cb := range rowBoxes {
			if cb.H < rowH {
				extra := rowH - cb.H
				va := "middle"
				if cb.Style != nil && cb.Style.VerticalAlign != "" && cb.Style.VerticalAlign != "baseline" {
					va = cb.Style.VerticalAlign
				}
				var dy float64
				switch va {
				case "middle":
					dy = extra / 2
				case "bottom":
					dy = extra
				}
				if dy != 0 {
					shiftBoxContents(cb, 0, dy)
				}
				cb.ContentH += extra
				cb.H = rowH
			}
			b.Children = append(b.Children, cb)
		}
		cy += rowH
	}
	return cy - contentY
}

// intrinsicCellContentW estimates the horizontal width of non-text descendants
// inside an empty-text table cell (e.g., an icon <img> or fixed-width <div>).
func (e *engine) intrinsicCellContentW(cell *dom.Node, cbW float64) float64 {
	best := 0.0
	var walk func(*dom.Node)
	walk = func(n *dom.Node) {
		for _, ch := range n.Children {
			if ch.Type != dom.TypeElement {
				continue
			}
			cst := e.style(ch)
			if cst.Display == "none" {
				continue
			}
			ml, _ := css.Resolve(cst.Margin[3], cst.FontSize, cbW)
			mr, _ := css.Resolve(cst.Margin[1], cst.FontSize, cbW)
			pl, _ := css.Resolve(cst.Padding[3], cst.FontSize, cbW)
			pr, _ := css.Resolve(cst.Padding[1], cst.FontSize, cbW)
			extra := ml + mr + cst.BorderWidth[1] + cst.BorderWidth[3]
			if cst.BoxSizing != "border-box" {
				extra += pl + pr
			}
			if cst.Width.Unit != css.UnitAuto && cst.Width.Unit != css.UnitPercent {
				if w, ok := css.Resolve(cst.Width, cst.FontSize, cbW); ok && w+extra > best {
					best = w + extra
				}
			}
			if img, ok := e.replacedElem(ch); ok {
				iw, _ := intrinsic(ch, img)
				if iw+extra > best {
					best = iw + extra
				}
			}
			walk(ch)
		}
	}
	walk(cell)
	return best
}

func (e *engine) replacedElem(n *dom.Node) (image.Image, bool) {
	if n.Tag != "img" && n.Tag != "canvas" && n.Tag != "video" && !(n.Tag == "svg" && e.replaced[n] != nil) {
		return nil, false
	}
	return e.replaced[n], true
}

func replacedSize(n *dom.Node, img image.Image, specW, specH float64, wSet, hSet bool) (float64, float64) {
	iw, ih := intrinsic(n, img)
	switch {
	case wSet && hSet:
		return specW, specH
	case wSet && iw > 0 && ih > 0:
		return specW, ih * specW / iw
	case hSet && iw > 0 && ih > 0:
		return iw * specH / ih, specH
	case wSet:
		if ih == 0 {
			ih = specW
		}
		return specW, ih
	case hSet:
		if iw == 0 {
			iw = specH
		}
		return iw, specH
	default:
		return iw, ih
	}
}

func intrinsic(n *dom.Node, img image.Image) (float64, float64) {
	aw, aok := attrPx(n, "width")
	ah, bok := attrPx(n, "height")
	var iw, ih float64
	if img != nil {
		b := img.Bounds()
		iw, ih = float64(b.Dx()), float64(b.Dy())
	}
	if n.Tag == "canvas" || (n.Tag == "video" && img == nil) {
		if !aok {
			aw, aok = 300, true
		}
		if !bok {
			ah, bok = 150, true
		}
	}
	switch {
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
		return aw, aw
	case bok:
		return ah, ah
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

func shadowHostOf(n *dom.Node) *dom.Node {
	for p := n; p != nil; p = p.Parent {
		if p.ShadowHost != nil {
			return p.ShadowHost
		}
	}
	return nil
}

func (e *engine) pseudoNode(host *dom.Node, tag string, pst *css.Style, cache *map[*dom.Node]*dom.Node) *dom.Node {
	if *cache == nil {
		*cache = map[*dom.Node]*dom.Node{}
	}
	if pn, ok := (*cache)[host]; ok {
		return pn
	}
	pn := &dom.Node{Type: dom.TypeElement, Tag: tag, Parent: host}
	if pst.Content != "" {
		pn.Children = []*dom.Node{{Type: dom.TypeText, Text: pst.Content, Parent: pn}}
	}
	(*cache)[host] = pn
	if e.pseudoStyles == nil {
		e.pseudoStyles = map[*dom.Node]*css.Style{}
	}
	e.pseudoStyles[pn] = pst
	return pn
}

func (e *engine) composedChildren(n *dom.Node) []*dom.Node {
	if n == nil {
		return nil
	}
	var kids []*dom.Node
	if n.ShadowRoot != nil {
		kids = expandShadowSlots(n.ShadowRoot.Children, n.Children)
	} else if host := shadowHostOf(n); host != nil {
		kids = expandShadowSlots(n.Children, host.Children)
	} else {
		kids = n.Children
	}
	if n.Type == dom.TypeElement {
		if st := e.styles[n]; st != nil && (st.Before != nil || st.After != nil) {
			out := make([]*dom.Node, 0, len(kids)+2)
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

func expandShadowSlots(shadowKids, lightKids []*dom.Node) []*dom.Node {
	var out []*dom.Node
	for _, c := range shadowKids {
		if c.Type == dom.TypeElement && c.Tag == "slot" {
			slotName := strings.TrimSpace(c.Get("name"))
			matched := 0
			for _, lc := range lightKids {
				if lc.Type == dom.TypeElement {
					if strings.TrimSpace(lc.Get("slot")) == slotName {
						out = append(out, lc)
						matched++
					}
				} else if slotName == "" && lc.Type == dom.TypeText && strings.TrimSpace(lc.Text) != "" {
					out = append(out, lc)
					matched++
				}
			}
			if matched == 0 {
				out = append(out, c.Children...)
			}
			continue
		}
		out = append(out, c)
	}
	return out
}

func (e *engine) containsBlock(n *dom.Node) bool {
	if n == nil || n.Type != dom.TypeElement {
		return false
	}
	if d := e.style(n).Display; d == "none" || isAtomicInlineDisplay(d) {
		// An atomic inline (inline-block, inline-flex, ...) is one box on its
		// parent's line: block descendants (Material buttons' absolutely
		// positioned ripple layers) stay inside it and never split the line.
		return false
	}
	for _, c := range e.composedChildren(n) {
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

func (e *engine) partition(n *dom.Node) []segment {
	hasBlock := false
	for _, c := range e.composedChildren(n) {
		if e.isBlock(c) || e.containsBlock(c) {
			hasBlock = true
			break
		}
	}
	var segs []segment
	var inl []*dom.Node
	flush := func() {
		if len(inl) == 0 {
			return
		}
		segs = append(segs, segment{inlines: append([]*dom.Node(nil), inl...)})
		inl = nil
	}
	var addChildren func(parent *dom.Node)
	addChildren = func(parent *dom.Node) {
		closedDetails := parent.Type == dom.TypeElement && parent.Tag == "details" && !parent.HasAttr("open")
		for _, c := range e.composedChildren(parent) {
			if closedDetails && (c.Type != dom.TypeElement || c.Tag != "summary") {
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
				addChildren(c)
				continue
			}
			if hasBlock && c.Type == dom.TypeText && strings.TrimSpace(c.Text) == "" {
				continue
			}
			inl = append(inl, c)
		}
	}
	addChildren(n)
	flush()
	return segs
}

func (e *engine) isBlock(n *dom.Node) bool {
	if n == nil || n.Type != dom.TypeElement {
		return false
	}
	st := e.style(n)
	if st.Display == "none" {
		return false
	}
	if st.Position == "absolute" || st.Position == "fixed" {
		return true
	}
	if st.Float == "left" || st.Float == "right" {
		return true
	}
	switch st.Display {
	case "block", "flex", "grid", "table", "table-row", "list-item":
		return true
	}
	return false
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

const (
	atomWord = iota
	atomSpace
	atomBreak
	atomImage
	atomBox
)

type atom struct {
	kind    int
	text    string
	st      *css.Style
	img     image.Image
	box     *Box
	w, h    float64
	face    *skia.Face
	advance float64
	node    *dom.Node
}

func (e *engine) wrapLines(nodes []*dom.Node, block *css.Style, x, y, maxW, cbH float64) []Line {
	atoms := e.collect(nodes, maxW, cbH, false)
	if len(atoms) == 0 {
		return nil
	}
	noWrap := block.WhiteSpace == "pre" || block.WhiteSpace == "nowrap"
	strutH, strutA, strutD := e.strut(block)

	type placedLine struct {
		built
		x, y, maxW float64
	}
	var lines []placedLine
	newLine := func() built {
		if e.quirks {
			// W3C Quirks Mode §3.4: in quirks mode, the block's strut does not
			// inflate a line box that contains only replaced or smaller inline elements.
			return built{}
		}
		return built{ascent: strutA, descent: strutD, height: strutH}
	}
	cur := newLine()
	penY := y

	lineBoxBounds := func(atY float64) (lx, lw, nextY float64) {
		if len(e.floats) == 0 {
			return x, maxW, atY
		}
		cy := atY
		for iter := 0; iter < 32; iter++ {
			availL, availR := e.floatBoundsAt(cy, strutH, x, x+maxW)
			if availR-availL >= 24 || (availL == x && availR == x+maxW) {
				return availL, availR - availL, cy
			}
			ny, ok := e.nextFloatStepY(cy, strutH)
			if !ok || ny <= cy {
				return availL, availR - availL, cy
			}
			cy = ny
		}
		availL, availR := e.floatBoundsAt(cy, strutH, x, x+maxW)
		return availL, availR - availL, cy
	}

	lineX, lineMaxW, ny := lineBoxBounds(penY)
	penY = ny
	limit := lineMaxW
	if noWrap {
		limit = 1e12
	}

	flush := func(force bool) {
		cur.trimSpace()
		if len(cur.runs) == 0 {
			if !force {
				cur = newLine()
				return
			}
			// Explicit <br> on an empty line emits an empty line box of strut height.
			cur = built{ascent: strutA, descent: strutD, height: strutH}
		}
		if cur.height < cur.ascent+cur.descent {
			cur.height = cur.ascent + cur.descent
		}
		if cur.height == 0 {
			cur.ascent, cur.descent, cur.height = strutA, strutD, strutH
		}
		lines = append(lines, placedLine{built: cur, x: lineX, y: penY, maxW: lineMaxW})
		penY += cur.height
		cur = newLine()
		lineX, lineMaxW, penY = lineBoxBounds(penY)
		limit = lineMaxW
		if noWrap {
			limit = 1e12
		}
	}
	for i, a := range atoms {
		switch a.kind {
		case atomBreak:
			flush(true)
		case atomSpace:
			if len(cur.runs) == 0 {
				continue
			}
			if cur.width+a.advance > limit && cur.width > 0 {
				flush(false)
				continue
			}
			cur.add(Run{Text: " ", X: 0, W: a.advance, Face: a.face, Color: a.st.Color, Node: a.node}, a.advance, a.face, 0)
		case atomWord:
			// Keep consecutive word atoms with no intervening space (e.g. "<a>desktops</a>,") together.
			if i == 0 || atoms[i-1].kind != atomWord {
				clusterW := a.advance
				for j := i + 1; j < len(atoms) && atoms[j].kind == atomWord; j++ {
					clusterW += atoms[j].advance
				}
				if cur.width > 0 && cur.width+clusterW > limit {
					flush(false)
				}
			}
			cur.add(Run{Text: a.text, W: a.advance, Face: a.face, Color: a.st.Color, Node: a.node}, a.advance, a.face, 0)
		case atomImage:
			if cur.width > 0 && cur.width+a.w > limit {
				flush(false)
			}
			cur.add(Run{Img: a.img, W: a.w, ImgW: a.w, ImgH: a.h, Node: a.node, Style: a.st}, a.w, nil, a.h)
		case atomBox:
			if cur.width > 0 && cur.width+a.w > limit {
				flush(false)
			}
			cur.add(Run{Box: a.box, W: a.w, Node: a.node, Style: a.st}, a.w, nil, a.h)
		}
	}
	flush(false)

	var out []Line
	for _, ln := range lines {
		shift := 0.0
		switch block.TextAlign {
		case "center":
			if ln.maxW > ln.width {
				shift = (ln.maxW - ln.width) / 2
			}
		case "right":
			if ln.maxW > ln.width {
				shift = ln.maxW - ln.width
			}
		}
		line := Line{
			Y:        ln.y,
			H:        ln.height,
			Baseline: ln.y + ln.ascent,
		}
		px := ln.x + shift
		for _, r := range ln.runs {
			r.X = px
			if r.Box != nil {
				targetX := px + r.Box.Margin[3]
				targetY := ln.y + (ln.height-r.Box.H)/2
				shiftBox(r.Box, targetX-r.Box.X, targetY-r.Box.Y)
			}
			px += r.W
			line.Runs = append(line.Runs, r)
		}
		out = append(out, line)
	}
	return out
}

type built struct {
	runs            []Run
	width           float64
	ascent, descent float64
	height          float64
}

func (b *built) add(r Run, w float64, face *skia.Face, imgH float64) {
	b.runs = append(b.runs, r)
	b.width += w
	if face != nil {
		if face.Ascent > b.ascent {
			b.ascent = face.Ascent
		}
		if face.Descent > b.descent {
			b.descent = face.Descent
		}
		h := face.Ascent + face.Descent + face.LineGap
		if h > b.height {
			b.height = h
		}
	}
	if imgH > b.height {
		b.height = imgH
	}
}

func (b *built) trimSpace() {
	for len(b.runs) > 0 {
		last := b.runs[len(b.runs)-1]
		if last.Text != " " || last.Img != nil {
			return
		}
		b.width -= last.W
		b.runs = b.runs[:len(b.runs)-1]
	}
}

func (e *engine) strut(st *css.Style) (h, ascent, descent float64) {
	if st.FontSize <= 0 {
		if st.LineHeight.Unit == css.UnitPx && st.LineHeight.Value > 0 {
			return st.LineHeight.Value, st.LineHeight.Value, 0
		}
		return 0, 0, 0
	}
	face := e.fonts.Face(st.FontFamily, st.FontSize, st.FontWeight, st.FontStyle == "italic")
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
	extra := h - (face.Ascent + face.Descent)
	if !explicitLH && extra < 0 {
		extra = 0
		h = face.Ascent + face.Descent
	}
	return h, face.Ascent + extra/2, face.Descent + extra/2
}

func (e *engine) collect(nodes []*dom.Node, cbW, cbH float64, forMeasure bool) []atom {
	var out []atom
	for _, n := range nodes {
		e.collectOne(n, cbW, cbH, forMeasure, &out)
	}
	return out
}

func (e *engine) collectOne(n *dom.Node, cbW, cbH float64, forMeasure bool, out *[]atom) {
	if n == nil {
		return
	}
	if n.Type == dom.TypeText {
		st := e.style(n.Parent)
		start := len(*out)
		e.appendText(n.Text, st, out)
		for i := start; i < len(*out); i++ {
			(*out)[i].node = n.Parent
		}
		return
	}
	if n.Type != dom.TypeElement {
		return
	}
	st := e.style(n)
	if st.Display == "none" || n.HasAttr("hidden") || n.HasAttr("popover") || (n.Tag == "dialog" && !n.HasAttr("open")) {
		return
	}
	if n.Tag == "input" && strings.EqualFold(n.Get("type"), "hidden") {
		return
	}
	if n.Tag == "br" {
		*out = append(*out, atom{kind: atomBreak, st: st})
		return
	}
	if n.Tag == "img" || n.Tag == "canvas" || n.Tag == "video" || (n.Tag == "svg" && e.replaced[n] != nil) {
		if st.Display == "block" {
			return
		}
		img := e.replaced[n]
		w, h := replacedSize(n, img, 0, 0, false, false)
		if st.Width.Unit != css.UnitAuto || st.Height.Unit != css.UnitAuto {
			var sw, sh float64
			ws, hs := false, false
			if st.Width.Unit != css.UnitAuto {
				if v, ok := css.Resolve(st.Width, st.FontSize, cbW); ok {
					sw, ws = v, true
				}
			}
			if st.Height.Unit != css.UnitAuto {
				if v, ok := css.Resolve(st.Height, st.FontSize, cbH); ok {
					sh, hs = v, true
				}
			}
			w, h = replacedSize(n, img, sw, sh, ws, hs)
		}
		if n.Tag == "svg" && st.Width.Unit == css.UnitAuto && st.Height.Unit == css.UnitAuto && n.Get("width") == "" && n.Get("height") == "" && cbW > 0 && w > cbW {
			if w > 0 {
				h = h * cbW / w
			}
			w = cbW
		}
		if st.MaxWidth.Unit != css.UnitAuto {
			if mw, ok := css.Resolve(st.MaxWidth, st.FontSize, cbW); ok && mw > 0 && w > mw {
				if st.Height.Unit == css.UnitAuto && w > 0 {
					h = h * mw / w
				}
				w = mw
			}
		}
		*out = append(*out, atom{kind: atomImage, st: st, img: img, w: w, h: h, node: n})
		return
	}
	if st.Display == "inline-block" || st.Display == "inline-flex" || st.Display == "inline-table" || st.Display == "inline-grid" ||
		st.Display == "block" || st.Display == "flex" || st.Display == "table" || st.Display == "grid" {
		ml, _ := marginUsed(st.Margin[3], st.FontSize, cbW)
		mr, _ := marginUsed(st.Margin[1], st.FontSize, cbW)
		if forMeasure {
			w := e.intrinsicBorderBoxWidth(n, cbW) + ml + mr
			*out = append(*out, atom{kind: atomBox, st: st, w: w, node: n})
			return
		}
		slotW := cbW
		if st.Width.Unit == css.UnitAuto {
			iw := e.intrinsicBorderBoxWidth(n, cbW) + ml + mr
			if iw > 0 && iw < slotW {
				slotW = iw
			}
		}
		child := e.layoutBlock(n, 0, 0, slotW, cbH)
		if child != nil {
			w := child.Margin[3] + child.W + child.Margin[1]
			h := child.Margin[0] + child.H + child.Margin[2]
			*out = append(*out, atom{kind: atomBox, box: child, st: st, w: w, h: h, node: n})
		}
		return
	}
	padL, _ := css.Resolve(st.Padding[3], st.FontSize, cbW)
	marL, _ := css.Resolve(st.Margin[3], st.FontSize, cbW)
	padR, _ := css.Resolve(st.Padding[1], st.FontSize, cbW)
	marR, _ := css.Resolve(st.Margin[1], st.FontSize, cbW)
	leadGap := padL + marL
	trailGap := padR + marR
	if leadGap > 0 && len(*out) > 0 && (*out)[len(*out)-1].kind != atomSpace {
		face := e.fonts.Face(st.FontFamily, st.FontSize, st.FontWeight, st.FontStyle == "italic")
		*out = append(*out, atom{kind: atomSpace, text: " ", st: st, face: face, advance: leadGap, node: n})
	}
	before := len(*out)
	for _, c := range e.composedChildren(n) {
		e.collectOne(c, cbW, cbH, forMeasure, out)
	}
	if trailGap > 0 && len(*out) > before && (*out)[len(*out)-1].kind != atomSpace {
		face := e.fonts.Face(st.FontFamily, st.FontSize, st.FontWeight, st.FontStyle == "italic")
		*out = append(*out, atom{kind: atomSpace, text: " ", st: st, face: face, advance: trailGap, node: n})
	}
}

func (e *engine) appendText(text string, st *css.Style, out *[]atom) {
	if text == "" || st.FontSize <= 0 {
		return
	}
	face := e.fonts.Face(st.FontFamily, st.FontSize, st.FontWeight, st.FontStyle == "italic")
	if icon, ok := face.Ligature(strings.TrimSpace(text)); ok {
		text = icon
	} else if lowFam := strings.ToLower(st.FontFamily); strings.Contains(lowFam, "material icon") || strings.Contains(lowFam, "material symbol") {
		if glyph, ok := materialIconGlyph(strings.TrimSpace(text)); ok {
			text = glyph
		}
	}
	if st.WhiteSpace == "pre" {
		start := 0
		for i := 0; i <= len(text); i++ {
			if i == len(text) || text[i] == '\n' {
				if start > 0 {
					*out = append(*out, atom{kind: atomBreak, st: st})
				}
				if i > start {
					line := text[start:i]
					*out = append(*out, atom{kind: atomWord, text: line, st: st, face: face, advance: face.Measure(line)})
				}
				start = i + 1
			}
		}
		return
	}
	sp := -1.0
	emitSpace := func() {
		if sp < 0 {
			sp = face.Measure(" ")
		}
		*out = append(*out, atom{kind: atomSpace, text: " ", st: st, face: face, advance: sp})
	}
	wordStart := -1
	inSpace := false
	for i, r := range text {
		if unicode.IsSpace(r) {
			if wordStart >= 0 {
				w := text[wordStart:i]
				*out = append(*out, atom{kind: atomWord, text: w, st: st, face: face, advance: face.Measure(w)})
				wordStart = -1
			}
			inSpace = true
			continue
		}
		if inSpace {
			emitSpace()
			inSpace = false
		}
		if wordStart < 0 {
			wordStart = i
		}
	}
	if wordStart >= 0 {
		w := text[wordStart:]
		*out = append(*out, atom{kind: atomWord, text: w, st: st, face: face, advance: face.Measure(w)})
	}
	if inSpace {
		emitSpace()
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
