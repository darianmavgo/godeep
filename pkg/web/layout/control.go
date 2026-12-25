package layout

import (
	"image/color"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

// The sizes here are Chrome's on Windows.

const (
	menuLead    = 4.0  // before the text of a drop-down
	menuArrow   = 16.0 // after it
	groupIndent = 15.0 // of an option in a group
	barWidth    = 15.0 // a textarea has room for a scroll bar
)

// IsMenu reports whether n is a <select> that shows one option and opens a
// list of them; others show the list itself.
func IsMenu(n *dom.Node) bool {
	return n != nil && n.Type == dom.TypeElement && n.Tag == "select" && !n.HasAttr("multiple") && attrInt(n, "size", 1) <= 1
}

func attrInt(n *dom.Node, name string, or int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(n.Get(name))); err == nil && v > 0 {
		return min(v, 10000)
	}
	return or
}

// Options are the options of a <select>, in order.
func Options(sel *dom.Node) (opts []*dom.Node) {
	for _, c := range sel.Children {
		switch {
		case c.Type != dom.TypeElement:
		case c.Tag == "option":
			opts = append(opts, c)
		default: // an optgroup
			opts = append(opts, Options(c)...)
		}
	}
	return opts
}

// OptionLabel is the text an option or a group of them is shown with.
func OptionLabel(n *dom.Node) string {
	if v := n.Get("label"); v != "" || n.Tag != "option" {
		return v
	}
	return strings.Join(strings.Fields(n.TextContent()), " ")
}

// Chosen is the option that a drop-down shows, or nil.
func Chosen(sel *dom.Node) (chosen *dom.Node) {
	opts := Options(sel)
	for _, o := range opts {
		if o.HasAttr("selected") {
			chosen = o
		}
	}
	if chosen != nil {
		return chosen
	}
	for _, o := range opts {
		if !o.HasAttr("disabled") {
			return o
		}
	}
	return nil
}

func isField(n *dom.Node) bool {
	return n.Tag == "input" || n.Tag == "textarea" || n.Tag == "select"
}

// fieldSize is the size a form field's content has if it isn't given one.
func (e *engine) fieldSize(n *dom.Node, st *css.Style) (w, h float64, ok bool) {
	if !isField(n) || n.Tag == "select" && !IsMenu(n) {
		return 0, 0, false
	}
	strutH, _, _ := e.strut(st)
	face := e.styleFace(st)
	// Fields are as many letters wide as they say, by the letter x, which may
	// be rounded up.
	letter := face.Measure("x") - st.LetterSpacing
	letter = max(letter, face.Round(letter))
	switch n.Tag {
	case "select":
		opts := Options(n)
		if chosen := Chosen(n); st.FieldByText && chosen != nil {
			opts = []*dom.Node{chosen}
		}
		for _, o := range opts {
			in := 0.0
			if o.Parent.Tag == "optgroup" {
				in = groupIndent
			}
			w = max(w, face.Ceil(in+face.Measure(OptionLabel(o))))
		}
		if st.Appearance == "none" {
			return w, strutH, true
		}
		return menuLead + w + menuArrow, face.Ascent + face.Descent + 2, true
	case "textarea":
		if st.FieldByText {
			for line := range strings.SplitSeq(fieldText(n), "\n") {
				w = max(w, face.Measure(line))
				h += strutH
			}
			return max(1, w), h, true
		}
		bar := barWidth
		if st.OverflowY == "hidden" || st.OverflowY == "clip" {
			bar = 0
		}
		return face.Ceil(letter*float64(attrInt(n, "cols", 20)) + bar), strutH * float64(attrInt(n, "rows", 2)), true
	}
	switch strings.ToLower(strings.TrimSpace(n.Get("type"))) {
	case "checkbox", "radio":
		return 13, 13, true
	case "submit", "button", "reset":
		return face.Measure(buttonLabel(n)), strutH, true
	case "range":
		h, m := trackHeight(st, 0)
		return 129, h + m[0] + m[2], true
	case "color":
		return 44, swatchHeight(st), true
	case "file":
		if bs := fileButtonStyle(st); bs != nil {
			own, _, _ := e.strut(bs)
			_, h := partSize(bs, 0, 0, 0, own)
			m := resolveSides(bs.Margin, bs.FontSize, 0)
			return face.Ceil(34 * face.Measure("0")), max(strutH, h+m[0]+m[2]), true
		}
		return face.Ceil(34 * face.Measure("0")), strutH + 6, true
	case "date", "time", "datetime-local", "month", "week":
		typ := FieldType(n)
		_, letters, fields := dateParts(typ, nil)
		iw, ih := dateIcon(typ, st.FontSize)
		return float64(letters)*face.Measure("0") + float64(2*fields) + iw, max(ih, strutH+2), true
	}
	if st.FieldByText {
		text := fieldText(n)
		if FieldType(n) == "password" && n.Get("value") != "" {
			text = strings.Repeat("•", utf8.RuneCountInString(text))
		}
		w = face.Measure(text)
		if FieldType(n) == "number" && st.Appearance != "none" && st.Appearance != "textfield" {
			w += barWidth
		}
		return max(1, w), strutH, true
	}
	widest := face.Widest // there is room for that one once
	if widest == 0 {
		widest = face.Round(2.66 * st.FontSize) // Arial's
	}
	return face.Ceil(letter*float64(attrInt(n, "size", 20)) + max(0, widest-letter)), strutH, true
}

// fieldText is what is seen in a text field: what was typed, or else its
// placeholder.
func fieldText(n *dom.Node) string {
	text := n.Get("value")
	if n.Tag == "textarea" && !n.HasAttr("value") {
		text = n.TextContent()
	}
	if text == "" {
		text = n.Get("placeholder")
	}
	return text
}

// buttonLabel is what an <input> that is a button says.
func buttonLabel(n *dom.Node) string {
	if n.HasAttr("value") {
		return n.Get("value")
	}
	switch strings.ToLower(strings.TrimSpace(n.Get("type"))) {
	case "submit":
		return "Submit"
	case "reset":
		return "Reset"
	}
	return ""
}

// layoutMenu puts the chosen option in a drop-down.
func (e *engine) layoutMenu(b *Box, n *dom.Node, st *css.Style, x, y, w, specH float64, heightSet bool) float64 {
	b.Focused = n == e.focused
	_, h, _ := e.fieldSize(n, st)
	face := e.styleFace(st)
	if st.Appearance != "none" {
		if st.RTL {
			x += menuArrow
		} else {
			x += menuLead
		}
		w -= menuLead + menuArrow
	}
	if heightSet {
		y += (specH - h) / 2
	}
	text := face.Ascent + face.Descent
	b.base = face.Round(y+(h-text)/2) + face.Ascent
	o := Chosen(n)
	if o == nil {
		return h
	}
	label := fitText(face, OptionLabel(o), w)
	if label == "" {
		return h
	}
	run := Run{Text: label, X: x, W: face.Measure(label), Face: face, Color: st.Ink(), Node: n}
	switch st.TextAlign {
	case "center":
		run.X += max(0, (w-run.W)/2)
	case "right":
		run.X += max(0, w-run.W)
	}
	b.Lines = []Line{{Y: b.base - face.Ascent, H: text, Baseline: b.base, Runs: []Run{run}}}
	return h
}

// fitText is as much of the start of s as goes in w.
func fitText(face *skia.Face, s string, w float64) string {
	if face.Measure(s) <= w+0.5 {
		return s
	}
	end := 0
	for i := range s {
		if i > 0 && face.Measure(s[:i]) > w {
			break
		}
		end = i
	}
	return s[:end]
}

// MenuRow is an option, or the name of a group of them, in an open drop-down.
type MenuRow struct {
	Node *dom.Node
	Y, H float64
}

// Menu is the list of a drop-down that is open.
type Menu struct {
	Box  *Box
	Rows []MenuRow // those in view
}

const menuPad = 4.0

// NewMenu makes the list of sel, whose box is at x, y and w by h, to go
// between top and bottom. The first row in view is first, if there isn't room
// for all of them, and hot is the one that is marked.
func NewMenu(sel *dom.Node, st *css.Style, fonts *skia.Fonts, x, y, w, h, top, bottom float64, first int, hot *dom.Node) *Menu {
	rows := menuRows(sel)
	face := fonts.Face(st.FontFamily, st.FontSize, st.FontWeight, st.FontStyle == "italic")
	bold := fonts.Face(st.FontFamily, st.FontSize, 700, st.FontStyle == "italic")
	rowH := face.Ascent + face.Descent + 2
	const maxRows = 20
	below, above := bottom-(y+h), y-top
	room := max(below, above) - 2
	n := max(1, min(len(rows), maxRows, int(room/rowH)))
	first = max(0, min(first, len(rows)-n))
	boxH := float64(n)*rowH + 2
	menuY := y + h
	if boxH > below && above > below {
		menuY = y - boxH
	}
	for _, r := range rows {
		w = max(w, menuIndent(r)+face.Measure(OptionLabel(r))+menuPad+2)
	}
	white, ink := color.NRGBA{255, 255, 255, 255}, color.NRGBA{16, 16, 16, 255}
	if st.HasBG && st.Background.A == 255 {
		white, ink = st.Background, st.Color
	}
	edge := color.NRGBA{118, 118, 118, 255}
	ms := &css.Style{Display: "block", Position: "absolute", Opacity: 1, HasBG: true, Background: white, Color: ink,
		BorderColor: edge, BorderColors: [4]color.NRGBA{edge, edge, edge, edge}, HasZIndex: true, ZIndex: math.MaxInt32, Overflow: "hidden"}
	m := &Menu{Box: &Box{over: math.MaxInt32, Style: ms, X: x, Y: menuY, W: w, H: boxH, BorderW: [4]float64{1, 1, 1, 1}}}
	for i, r := range rows[first : first+n] {
		ry := menuY + 1 + float64(i)*rowH
		m.Rows = append(m.Rows, MenuRow{r, ry, rowH})
		f, col := face, ink
		rs := &css.Style{Display: "block", Opacity: 1}
		switch {
		case r == hot:
			rs.HasBG, rs.Background = true, color.NRGBA{25, 103, 210, 255}
			col = color.NRGBA{255, 255, 255, 255}
		case Disabled(r):
			col.A = 0x4d
		}
		if r.Tag != "option" {
			f = bold
		}
		label := OptionLabel(r)
		base := ry + 1 + face.Ascent
		m.Box.Children = append(m.Box.Children, &Box{Style: rs, X: x + 1, Y: ry, W: w - 2, H: rowH, Lines: []Line{{
			Y: ry, H: rowH, Baseline: base,
			Runs: []Run{{Text: label, X: x + 1 + menuIndent(r), W: f.Measure(label), Face: f, Color: col}},
		}}})
	}
	return m
}

// menuRows are the options and the groups that are in a list.
func menuRows(sel *dom.Node) (rows []*dom.Node) {
	for _, c := range sel.Children {
		if c.Type != dom.TypeElement || c.HasAttr("hidden") {
			continue
		}
		switch c.Tag {
		case "option":
			rows = append(rows, c)
		case "optgroup":
			rows = append(append(rows, c), menuRows(c)...)
		}
	}
	return rows
}

// MenuIndex is the row of n in the list of sel.
func MenuIndex(sel, n *dom.Node) int {
	for i, r := range menuRows(sel) {
		if r == n {
			return i
		}
	}
	return 0
}

func menuIndent(r *dom.Node) float64 {
	if r.Parent != nil && r.Parent.Tag == "optgroup" {
		return menuPad + groupIndent
	}
	return menuPad
}

// Disabled reports whether a row of a list can't be chosen.
func Disabled(r *dom.Node) bool {
	return r.Tag != "option" || r.HasAttr("disabled") || r.Parent != nil && r.Parent.Tag == "optgroup" && r.Parent.HasAttr("disabled")
}

// MenuLen is how many rows the list of sel has.
func MenuLen(sel *dom.Node) int { return len(menuRows(sel)) }

// PutOver adds a box of another layout to page, over all that is in it. The
// elements of that one aren't found at a point.
func PutOver(page, b *Box) {
	b.over = math.MaxInt32
	page.Children = append(page.Children, b)
	Stack(page)
}
