package gofargio

import (
	"image"
	"image/color"
	"strings"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/apps/gofar"
)

// row is one line of the page's list: the blocks flattened in order, so
// the list lays out only what is on screen.
type row struct {
	kind   gofar.BlockKind // BlockText, BlockHeading, BlockPre, BlockImage, BlockRule, BlockRow
	b      *gofar.Block
	spans  []gofar.Span
	level  int
	indent int
	quote  int
	marker string
	gapTop unit.Dp
	cols   int  // BlockRow: the table's column count
	first  bool // BlockRow: the table's first row
}

// flatten turns a page's blocks into rows.
func flatten(page *gofar.Block) []row {
	f := flattener{}
	f.block(page, 0, 0)
	return f.rows
}

type flattener struct {
	rows   []row
	marker string // a list item's bullet, for the next row
}

func (f *flattener) emit(r row) {
	r.marker, f.marker = f.marker, ""
	f.rows = append(f.rows, r)
}

func (f *flattener) block(b *gofar.Block, indent, quote int) {
	switch b.Kind {
	case gofar.BlockText:
		f.emit(row{kind: gofar.BlockText, b: b, spans: b.Spans, indent: indent, quote: quote, gapTop: 6})
	case gofar.BlockHeading:
		f.emit(row{kind: gofar.BlockHeading, b: b, spans: gather(b), level: b.Level, indent: indent, quote: quote, gapTop: headingGap(b.Level)})
		f.images(b, indent, quote)
	case gofar.BlockPre:
		f.emit(row{kind: gofar.BlockPre, b: b, spans: b.Spans, indent: indent, quote: quote, gapTop: 8})
	case gofar.BlockImage:
		f.emit(row{kind: gofar.BlockImage, b: b, indent: indent, quote: quote, gapTop: 8})
	case gofar.BlockRule:
		f.emit(row{kind: gofar.BlockRule, b: b, indent: indent, quote: quote, gapTop: 10})
	case gofar.BlockTable:
		cols := 0
		for _, r := range b.Children {
			if r.Kind == gofar.BlockRow {
				cols = max(cols, len(r.Children))
			}
		}
		first := true
		for _, r := range b.Children {
			switch {
			case r.Kind == gofar.BlockRow && cols > 0:
				gapTop := unit.Dp(0)
				if first {
					gapTop = 10
				}
				f.emit(row{kind: gofar.BlockRow, b: r, cols: cols, indent: indent, quote: quote, first: first, gapTop: gapTop})
				first = false
			default:
				f.block(r, indent, quote) // a caption
			}
		}
	case gofar.BlockList:
		for _, c := range b.Children {
			f.block(c, indent+1, quote)
		}
	case gofar.BlockItem:
		if b.Index > 0 {
			f.marker = itoa(b.Index) + "."
		} else {
			f.marker = "•"
		}
		for _, c := range b.Children {
			f.block(c, indent, quote)
		}
		if f.marker != "" { // an empty item
			f.emit(row{kind: gofar.BlockText, b: b, indent: indent, quote: quote, gapTop: 4})
		}
	case gofar.BlockQuote:
		for _, c := range b.Children {
			f.block(c, indent+1, quote+1)
		}
	default: // boxes, and rows or cells outside a table
		for _, c := range b.Children {
			f.block(c, indent, quote)
		}
	}
}

// images emits the images inside a block drawn as one text row.
func (f *flattener) images(b *gofar.Block, indent, quote int) {
	for _, c := range b.Children {
		if c.Kind == gofar.BlockImage {
			f.block(c, indent, quote)
		} else if c.Kind != gofar.BlockText {
			f.images(c, indent, quote)
		}
	}
}

func headingGap(level int) unit.Dp {
	if level <= 2 {
		return 22
	}
	return 14
}

// gather is all of b's inline text as one run, a break between blocks.
func gather(b *gofar.Block) []gofar.Span {
	var out []gofar.Span
	var walk func(*gofar.Block)
	walk = func(b *gofar.Block) {
		for _, c := range b.Children {
			switch c.Kind {
			case gofar.BlockText:
				if len(out) > 0 && len(c.Spans) > 0 {
					out = append(out, gofar.Span{Break: true})
				}
				out = append(out, c.Spans...)
			case gofar.BlockImage:
			default:
				walk(c)
			}
		}
	}
	out = append(out, b.Spans...)
	walk(b)
	return out
}

func spansText(sp []gofar.Span) string {
	var sb strings.Builder
	for _, s := range sp {
		if s.Break {
			sb.WriteByte(' ')
		}
		sb.WriteString(s.Text)
	}
	return strings.Join(strings.Fields(sb.String()), " ")
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

// ---- drawing the page

func (w *Tab) pageView(gtx layout.Context) {
	w.hover = ""
	material.List(w.th, &w.pageList).Layout(gtx, len(w.rows)+1, func(gtx layout.Context, i int) layout.Dimensions {
		if i == len(w.rows) {
			return layout.Dimensions{Size: image.Pt(0, gtx.Dp(48))}
		}
		r := w.rows[i]
		// The text column: centered, at most pageMaxW wide.
		total := gtx.Constraints.Max.X
		colW := min(total-gtx.Dp(48), gtx.Dp(pageMaxW))
		left := max(gtx.Dp(24), (total-colW)/2)
		if r.kind == gofar.BlockRow || r.kind == gofar.BlockImage || r.kind == gofar.BlockPre {
			colW = min(total-left-gtx.Dp(24), gtx.Dp(pageMaxW*1.4)) // wide things may use more
		}
		top := gtx.Dp(r.gapTop)
		if i == 0 {
			top = gtx.Dp(20)
		}
		in := gtx.Dp(indentW) * r.indent
		x := left + in
		width := max(gtx.Dp(80), colW-in)
		gtx.Constraints.Min = image.Point{}
		gtx.Constraints.Max.X = width
		st := op.Offset(image.Pt(x, top)).Push(gtx.Ops)
		d := w.drawRow(gtx, r, i)
		st.Pop()
		h := top + d.Size.Y
		for q := range r.quote {
			qx := left + gtx.Dp(indentW)*(r.indent-r.quote+q) + gtx.Dp(6)
			fillAt(gtx, w.pal.ruleStrong, image.Rect(qx, 0, qx+gtx.Dp(3), h))
		}
		if r.marker != "" {
			mw := gtx.Dp(indentW)
			st := op.Offset(image.Pt(x-mw, top)).Push(gtx.Ops)
			gtx := gtx
			gtx.Constraints = layout.Exact(image.Pt(mw-gtx.Dp(6), gtx.Sp(bodySize(r))+gtx.Dp(6)))
			layout.NE.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return w.text(gtx, r.marker, prose, bodySize(r), w.pal.dim, font.Normal)
			})
			st.Pop()
		}
		return layout.Dimensions{Size: image.Pt(total, h)}
	})
}

func bodySize(r row) unit.Sp {
	if r.kind == gofar.BlockHeading {
		return headingSize(r.level)
	}
	return 15
}

func headingSize(level int) unit.Sp {
	switch level {
	case 1:
		return 28
	case 2:
		return 22
	case 3:
		return 18
	case 4:
		return 16
	}
	return 14
}

func (w *Tab) drawRow(gtx layout.Context, r row, i int) layout.Dimensions {
	switch r.kind {
	case gofar.BlockHeading:
		return w.flow(gtx, r.spans, style{font: prose, size: headingSize(r.level), weight: font.Bold, color: w.pal.body}, r.b, i)
	case gofar.BlockPre:
		return w.preRow(gtx, r)
	case gofar.BlockImage:
		return w.imageRow(gtx, r.b)
	case gofar.BlockRule:
		hline(gtx, w.pal.rule, gtx.Dp(4), gtx.Constraints.Max.X)
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(9))}
	case gofar.BlockRow:
		return w.tableRow(gtx, r, i)
	}
	return w.flow(gtx, r.spans, style{font: prose, size: 15, color: w.pal.body}, r.b, i)
}

type style struct {
	font   font.Font
	size   unit.Sp
	weight font.Weight
	color  color.NRGBA
}

// word is one placed word of a flow.
type word struct {
	call op.CallOp
	size image.Point
	x    int
	href string
	key  linkKey
}

// flow lays out styled spans as wrapped words: links click through and
// underline, code is monospace.
func (w *Tab) flow(gtx layout.Context, spans []gofar.Span, base style, b *gofar.Block, rowIdx int) layout.Dimensions {
	maxW := gtx.Constraints.Max.X
	space := gtx.Sp(base.size) * 3 / 10
	var line []word
	x, y, lineH := 0, 0, 0
	lineGap := gtx.Sp(base.size) / 4
	flush := func() {
		for _, wd := range line {
			st := op.Offset(image.Pt(wd.x, y+lineH-wd.size.Y)).Push(gtx.Ops)
			if wd.href != "" {
				w.linkWord(gtx, wd)
			} else {
				wd.call.Add(gtx.Ops)
			}
			st.Pop()
		}
		if lineH == 0 && len(line) == 0 {
			lineH = gtx.Sp(base.size)
		}
		y += lineH + lineGap
		line, x, lineH = nil, 0, 0
	}
	for si, sp := range spans {
		if sp.Break && (len(line) > 0 || si > 0) {
			flush()
		}
		st := base
		if sp.Bold {
			st.weight = font.Bold
		}
		if sp.Italic {
			st.font.Style = font.Italic
		}
		if sp.Code {
			st.font = mono
			st.size = base.size * 0.9
			st.color = w.pal.code
		}
		if sp.Href != "" {
			st.color = w.pal.link
		}
		text := sp.Text
		if strings.HasPrefix(text, " ") && x > 0 {
			x += space
		}
		words := strings.Fields(text)
		for wi, tok := range words {
			m := op.Record(gtx.Ops)
			lgtx := gtx
			lgtx.Constraints = layout.Constraints{Max: image.Pt(maxW, gtx.Constraints.Max.Y)}
			d := w.text(lgtx, tok, st.font, st.size, st.color, st.weight)
			call := m.Stop()
			if x > 0 && x+d.Size.X > maxW {
				flush()
			}
			line = append(line, word{call: call, size: d.Size, x: x, href: sp.Href,
				key: linkKey{b: b, span: si, word: wi, row: rowIdx}})
			x += d.Size.X
			lineH = max(lineH, d.Size.Y)
			if wi < len(words)-1 || strings.HasSuffix(text, " ") {
				x += space
			}
		}
	}
	if len(line) > 0 {
		flush()
	}
	return layout.Dimensions{Size: image.Pt(maxW, max(0, y-lineGap))}
}

func (w *Tab) linkWord(gtx layout.Context, wd word) {
	c := w.links[wd.key]
	if c == nil {
		c = new(widget.Clickable)
		w.links[wd.key] = c
	}
	for {
		click, ok := c.Update(gtx)
		if !ok || w.doc == nil {
			break
		}
		href := gofar.ResolveHref(w.doc.Target, wd.href)
		switch {
		case click.Modifiers.Contain(key.ModShortcut | key.ModShift):
			w.win.openTab(href, true) // ⌘⇧-click: a new tab, shown
		case click.Modifiers.Contain(key.ModShortcut):
			w.win.openTab(href, false) // ⌘-click: a new tab behind this one
		default:
			w.navigate(href, true)
		}
	}
	if c.Hovered() {
		w.hover = gofar.ResolveHref(w.doc.Target, wd.href)
	}
	c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		pointer.CursorPointer.Add(gtx.Ops)
		wd.call.Add(gtx.Ops)
		if c.Hovered() {
			fillAt(gtx, w.pal.link, image.Rect(0, wd.size.Y-1, wd.size.X, wd.size.Y))
		}
		return layout.Dimensions{Size: wd.size}
	})
}

func (w *Tab) preRow(gtx layout.Context, r row) layout.Dimensions {
	text := ""
	for _, s := range r.spans {
		if s.Break {
			text += "\n"
		}
		text += s.Text
	}
	lines := strings.Split(text, "\n")
	pad := gtx.Dp(12)
	lineH := gtx.Sp(13) + gtx.Dp(5)
	h := len(lines)*lineH + 2*pad
	sz := image.Pt(gtx.Constraints.Max.X, h)
	w.rounded(gtx, sz, w.pal.head)
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	for i, l := range lines {
		st := op.Offset(image.Pt(pad, pad+i*lineH)).Push(gtx.Ops)
		gtx := gtx
		gtx.Constraints.Max.X = 1 << 20 // no wrapping: the box clips
		w.text(gtx, strings.ReplaceAll(l, "\t", "    "), mono, 13, w.pal.ink, font.Normal)
		st.Pop()
	}
	return layout.Dimensions{Size: sz}
}

// imageRow draws an image at its own size (a pixel to a dp, the way a
// CSS pixel is), scaled down to the column; before it loads, its alt
// text in a box of its declared size.
func (w *Tab) imageRow(gtx layout.Context, b *gofar.Block) layout.Dimensions {
	maxW := gtx.Constraints.Max.X
	if imgOp, ok := w.images[b.Src]; ok {
		n := w.sizes[b.Src]
		want := n
		if b.W > 0 {
			want = image.Pt(b.W, max(1, n.Y*b.W/max(1, n.X)))
			if b.H > 0 {
				want.Y = b.H
			}
		}
		sz := fitIn(image.Pt(gtx.Dp(unit.Dp(want.X)), gtx.Dp(unit.Dp(want.Y))), image.Pt(maxW, 1<<20))
		gtx.Constraints = layout.Exact(sz)
		return widget.Image{Src: imgOp, Fit: widget.Fill}.Layout(gtx)
	}
	label := "image"
	if b.Alt != "" {
		label = b.Alt
	}
	if b.W > 0 && b.H > 0 {
		sz := fitIn(image.Pt(gtx.Dp(unit.Dp(b.W)), gtx.Dp(unit.Dp(b.H))), image.Pt(maxW, 1<<20))
		w.rounded(gtx, sz, w.pal.head)
		st := op.Offset(image.Pt(gtx.Dp(8), gtx.Dp(6))).Push(gtx.Ops)
		w.text(gtx, label, sans, 12, w.pal.dim, font.Normal)
		st.Pop()
		return layout.Dimensions{Size: sz}
	}
	return w.text(gtx, "▫ "+label, sans, 12, w.pal.dim, font.Normal)
}

// tableRow draws one row of a table: equal columns, header cells bold on
// the header colour, hairlines between.
func (w *Tab) tableRow(gtx layout.Context, r row, rowIdx int) layout.Dimensions {
	total := gtx.Constraints.Max.X
	colW := total / r.cols
	pad := gtx.Dp(8)
	type cell struct {
		call   op.CallOp
		h      int
		header bool
	}
	cells := make([]cell, len(r.b.Children))
	rowHt := gtx.Dp(rowH)
	for ci, c := range r.b.Children {
		m := op.Record(gtx.Ops)
		cgtx := gtx
		cgtx.Constraints = layout.Constraints{Max: image.Pt(max(1, colW-2*pad), 1<<20)}
		st := style{font: prose, size: 14, color: w.pal.body}
		if c.Header {
			st.weight = font.Bold
		}
		d := w.flow(cgtx, gather(c), st, c, rowIdx)
		cells[ci] = cell{call: m.Stop(), h: d.Size.Y, header: c.Header}
		rowHt = max(rowHt, d.Size.Y+2*pad)
	}
	if r.first {
		hline(gtx, w.pal.ruleStrong, 0, total)
	}
	for ci, c := range cells {
		x := ci * colW
		if c.header {
			fillAt(gtx, w.pal.head, image.Rect(x, 0, x+colW, rowHt))
		}
		st := op.Offset(image.Pt(x+pad, pad)).Push(gtx.Ops)
		c.call.Add(gtx.Ops)
		st.Pop()
	}
	hline(gtx, w.pal.rule, rowHt-1, total)
	return layout.Dimensions{Size: image.Pt(total, rowHt)}
}

func pt(x, y float32) f32.Point { return f32.Pt(x, y) }
