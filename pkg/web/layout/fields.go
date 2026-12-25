package layout

import (
	"image/color"
	"math"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

// FieldType is the type of an <input>, "text" for one that has none.
func FieldType(n *dom.Node) string {
	if n == nil || n.Tag != "input" {
		return ""
	}
	if t := strings.ToLower(strings.TrimSpace(n.Get("type"))); t != "" {
		return t
	}
	return "text"
}

// IsDate reports whether n is a field for a date or a time.
func IsDate(n *dom.Node) bool {
	switch FieldType(n) {
	case "date", "time", "datetime-local", "month", "week":
		return true
	}
	return false
}

// A datePart is what is read of a date or typed, or what is between two.
type datePart struct {
	text  string
	field bool
}

// dateParts is how a date or time field shows its value, and the letters and
// parts there is room for.
func dateParts(typ, val string) (parts []datePart, letters, fields int) {
	val = strings.TrimSpace(val)
	at := func(layouts ...string) (time.Time, bool) {
		for _, l := range layouts {
			if t, err := time.Parse(l, val); err == nil {
				return t, true
			}
		}
		return time.Time{}, false
	}
	var t time.Time
	set := false
	put := func(format, empty, after string) {
		s := empty
		if set {
			s = t.Format(format)
		}
		parts = append(parts, datePart{s, true})
		if after != "" {
			parts = append(parts, datePart{text: after})
		}
	}
	day := func() { put("2006", "yyyy", "-"); put("01", "mm", "-"); put("02", "dd", "") }
	clock := func() { put("03", "--", ":"); put("04", "--", " "); put("PM", "--", "") }
	switch typ {
	case "date":
		t, set = at("2006-01-02")
		day()
		return parts, 10, 3
	case "time":
		t, set = at("15:04", "15:04:05", "15:04:05.999")
		clock()
		return parts, 8, 3
	case "datetime-local":
		t, set = at("2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02T15:04:05")
		day()
		parts = append(parts, datePart{text: " "})
		clock()
		return parts, 19, 6
	case "month":
		t, set = at("2006-01")
		put("January", "---------", " ")
		put("2006", "----", "")
		return parts, 14, 2
	}
	year, week, ok := strings.Cut(strings.ToUpper(val), "-W")
	if w, err := strconv.Atoi(week); !ok || err != nil || w < 1 || w > 53 || len(year) != 4 {
		year, week = "----", "--"
	}
	return []datePart{{"Week ", false}, {week, true}, {", ", false}, {year, true}}, 13, 2
}

// The room of the icon at the end of a date or time field, in letters' sizes
// and pixels.
func dateIcon(typ string, size float64) (w, h float64) {
	if typ == "time" {
		return 1.05*size + 14, 1.05*size + 6
	}
	return size + 18.4, size + 4
}

var placeholderColor = color.NRGBA{R: 0x75, G: 0x75, B: 0x75, A: 255} // Chromium's default

// layoutDate puts the parts of a date or time in its field.
func (e *engine) layoutDate(b *Box, n *dom.Node, st *css.Style, x, y, h float64) {
	face := e.styleFace(st)
	strutH, strutA, _ := e.strut(st)
	y += math.Ceil((h - strutH) / 2)
	b.base = y + strutA
	parts, _, _ := dateParts(FieldType(n), n.Get("value"))
	ln := Line{Y: y, H: strutH, Baseline: b.base}
	for _, p := range parts {
		if p.field {
			x++
		}
		run := Run{Text: p.text, X: x, W: face.Measure(p.text), Face: face, Color: st.Ink(), Node: n}
		ln.Runs = append(ln.Runs, run)
		if x += run.W; p.field {
			x++
		}
	}
	b.Lines = []Line{ln}
}

// FileButton is what the button of a file field says.
func FileButton(n *dom.Node) string {
	if n.HasAttr("multiple") {
		return "Choose Files"
	}
	return "Choose File"
}

const (
	fileSides = 16.0 // the button's padding and border
	fileGap   = 4.0  // after it
)

// layoutFile puts the button and the name in a file field.
func (e *engine) layoutFile(b *Box, n *dom.Node, st *css.Style, x, y, w float64) {
	face := e.styleFace(st)
	if bs := fileButtonStyle(st); bs != nil {
		e.layoutFileButton(b, n, st, bs, x, y, w)
		return
	}
	h := face.Ascent + face.Descent
	b.base = y + 3 + face.Ascent
	say := FileButton(n)
	button := Run{Text: say, X: x + fileSides/2, W: face.Measure(say), Face: face, Color: color.NRGBA{A: 255}, Node: n}
	if n.HasAttr("disabled") {
		button.Color = color.NRGBA{16, 16, 16, 77}
	}
	b.Button = button.W + fileSides
	none := cutMiddle(face, "No file chosen", w-b.Button-fileGap)
	name := Run{Text: none, X: x + b.Button + fileGap, W: face.Measure(none), Face: face, Color: st.Ink(), Node: n}
	b.Lines = []Line{{Y: y + 3, H: h, Baseline: b.base, Runs: []Run{button, name}}}
}

// layoutFileButton is layoutFile with a button that the page gives the style bs.
func (e *engine) layoutFileButton(b *Box, n *dom.Node, st, bs *css.Style, x, y, w float64) {
	face, own := e.styleFace(bs), e.styleFace(st)
	pad, m := resolveSides(bs.Padding, bs.FontSize, w), resolveSides(bs.Margin, bs.FontSize, w)
	lineH, up, _ := e.strut(bs)
	say := fileSays(n, bs)
	button := Run{Text: say, W: face.Measure(say), Face: face, Color: bs.Ink(), Node: n}
	wide, high := partSize(bs, w, 0, button.W, lineH)
	inX, inY := pad[3]+bs.BorderWidth[3], pad[0]+bs.BorderWidth[0]
	room := wide - inX - pad[1] - bs.BorderWidth[1]
	button.X = x + m[3] + inX + (room-button.W)/2
	text := y + m[0] + inY + (high-inY-pad[2]-bs.BorderWidth[2]-lineH)/2 // the top of the button's line
	b.base = text + up
	b.Button, b.ButtonIn = wide, [2]float64{text - y - m[0], high}
	at := x + m[3] + wide + m[1]
	none := cutMiddle(own, "No file chosen", x+w-at)
	name := Run{Text: none, X: at, W: own.Measure(none), Face: own, Color: st.Ink(), Node: n}
	b.Lines = []Line{{Y: text, H: lineH, Baseline: b.base, Runs: []Run{button, name}}}
}

// fileSays is what the button st of a file field shows.
func fileSays(n *dom.Node, st *css.Style) string {
	s := FileButton(n)
	switch st.TextTransform {
	case "uppercase":
		return strings.ToUpper(s)
	case "lowercase":
		return strings.ToLower(s)
	}
	return s
}

// cutMiddle is s with its middle left out if it is wider than w.
func cutMiddle(face *skia.Face, s string, w float64) string {
	if face.Measure(s) <= w+0.5 {
		return s
	}
	r := []rune(s)
	for keep := len(r) - 1; keep > 0; keep-- {
		if t := string(r[:(keep+1)/2]) + "…" + string(r[len(r)-keep/2:]); face.Measure(t) <= w {
			return t
		}
	}
	return ""
}

// number is the value of an attribute that is a number.
func number(n *dom.Node, name string, or float64) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(n.Get(name)), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return or
	}
	return v
}

// RangeValue is the value of a slider and the part of its way that it is at.
func RangeValue(n *dom.Node) (v, part float64) {
	lo, hi, _ := RangeLimits(n)
	if hi <= lo {
		return lo, 0
	}
	v = RangeNear(n, number(n, "value", lo+(hi-lo)/2))
	return v, (v - lo) / (hi - lo)
}

// RangeLimits are the least and the greatest value of a slider, and how far
// apart those between them are: 0 for any.
func RangeLimits(n *dom.Node) (lo, hi, step float64) {
	lo, hi = number(n, "min", 0), number(n, "max", 100)
	if step = number(n, "step", 1); strings.EqualFold(strings.TrimSpace(n.Get("step")), "any") {
		step = 0
	} else if step <= 0 {
		step = 1
	}
	return lo, max(lo, hi), step
}

// RangeNear is the value nearest to v that a slider can have.
func RangeNear(n *dom.Node, v float64) float64 {
	lo, hi, step := RangeLimits(n)
	v = max(lo, min(hi, v))
	if step == 0 {
		return v
	}
	if v = lo + math.Floor((v-lo)/step+0.5)*step; v > hi {
		v -= step
	}
	return math.Round(v*1e9) / 1e9
}

// ProgressPart is how much of a <progress> is done, or false if that isn't known.
func ProgressPart(n *dom.Node) (float64, bool) {
	if !n.HasAttr("value") {
		return 0, false
	}
	most := number(n, "max", 1)
	if most <= 0 {
		most = 1
	}
	return max(0, min(1, number(n, "value", 0)/most)), true
}

// MeterPart is how full a <meter> is, and how good that is: 0 the best, 2 the worst.
func MeterPart(n *dom.Node) (part float64, worse int) {
	lo := number(n, "min", 0)
	hi := max(lo, number(n, "max", 1))
	if hi <= lo {
		return 0, 0
	}
	in := func(v, a, z float64) float64 { return max(a, min(z, v)) }
	v := in(number(n, "value", 0), lo, hi)
	low := in(number(n, "low", lo), lo, hi)
	high := in(number(n, "high", hi), low, hi)
	best := in(number(n, "optimum", (lo+hi)/2), lo, hi)
	switch {
	case best < low:
		if v > high {
			worse = 2
		} else if v > low {
			worse = 1
		}
	case best > high:
		if v < low {
			worse = 2
		} else if v < high {
			worse = 1
		}
	case v < low || v > high:
		worse = 1
	}
	return (v - lo) / (hi - lo), worse
}

func isGauge(n *dom.Node) bool { return n.Tag == "progress" || n.Tag == "meter" }

// legendOf is the legend that stands in the top border of a fieldset.
func (e *engine) legendOf(n *dom.Node, st *css.Style) *dom.Node {
	if n.Tag != "fieldset" || st.Display != "block" && st.Display != "inline-block" {
		return nil
	}
	for _, c := range n.Children {
		if c.Type != dom.TypeElement || c.Tag != "legend" {
			continue
		}
		if ls := e.style(c); ls.Display == "none" || ls.Float == "left" || ls.Float == "right" || outOfFlow(ls) {
			return nil
		}
		return c
	}
	return nil
}

// raiseLegend gives a legend, until it is put back, the style that has it on
// the top border: up is what is above the content of the fieldset, pad the
// part of that which is padding.
func (e *engine) raiseLegend(leg *dom.Node, up, pad, cbW float64) (back func(b *Box)) {
	st, had := e.styles[leg]
	cp := *e.style(leg)
	mt, _ := marginUsed(cp.Margin[0], cp.FontSize, cbW)
	mb, _ := marginUsed(cp.Margin[2], cp.FontSize, cbW)
	cp.Margin[0] = css.Length{Unit: css.UnitPx, Value: mt - up}
	cp.Margin[2] = css.Length{Unit: css.UnitPx, Value: mb + pad}
	if cp.Width.Unit == css.UnitAuto {
		cp.Width = css.Length{Unit: css.UnitFitContent}
	}
	switch strings.ToLower(leg.Get("align")) {
	case "center":
		cp.Margin[1], cp.Margin[3] = css.Length{}, css.Length{}
	case "right":
		cp.Margin[3] = css.Length{}
	}
	e.styles[leg] = &cp
	return func(b *Box) {
		if had {
			e.styles[leg] = st
		} else {
			delete(e.styles, leg)
		}
		if c := boxOf(b, leg); c != nil {
			if had {
				c.Style = st
			}
			b.Legend = c
		}
	}
}

func boxOf(b *Box, n *dom.Node) *Box {
	for _, c := range b.Children {
		if c == nil {
			continue
		}
		if c.Node == n && !c.Anon {
			return c
		}
		if c.Anon {
			if in := boxOf(c, n); in != nil {
				return in
			}
		}
	}
	return nil
}

// SliderThumb is how wide the thumb of a slider is.
const SliderThumb = 16.0
