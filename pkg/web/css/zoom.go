package css

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// CSS zoom (css-viewport): all lengths of an element and of what is in it are so
// much larger. A Style has them as they are used, zoomed, and what Computed says
// of it is as it was before that.

// Zoomed is how much larger than written the lengths of st are: 1 for most.
func (st *Style) Zoomed() float64 {
	if st == nil || st.zoomed <= 0 {
		return 1
	}
	return st.zoomed
}

// parseZoom is the value of zoom, 1 for one that says nothing.
func parseZoom(s string, font float64) float64 {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "sign(") { // the only place for lengths in it
		s = strings.ReplaceAll(zoomText(s, font, func(unit string) bool { return unit == "em" }), "em", "px")
	}
	if v, ok := workOut(s, false); ok && v.v > 0 {
		switch v.kind {
		case sumPercent:
			return v.v / 100
		case sumNumber:
			return v.v
		}
	}
	return 1
}

func (l Length) times(z float64) Length {
	switch l.Unit {
	case UnitPx:
		l.Value *= z
	case UnitCalc:
		l.Expr = zoomText(l.Expr, z, onlyPx)
	}
	return l
}

// zoom makes the lengths that st has from its parent z times as large.
func (st *Style) zoom(z float64) {
	st.zoomed = st.Zoomed() * z
	for _, v := range [...]*float64{&st.FontSize, &st.LetterSpacing, &st.WordSpacing, &st.BorderSpacing[0], &st.BorderSpacing[1], &st.TextStroke.Width,
		&st.BorderWidth[0], &st.BorderWidth[1], &st.BorderWidth[2], &st.BorderWidth[3], &st.ColumnWidth, &st.ColumnRule.Width,
		&st.Outline.Width, &st.Outline.Offset, &st.RowGap.Px, &st.ColGap.Px} {
		*v *= z
	}
	for _, l := range [...]*Length{&st.TextIndent, &st.LineHeight, &st.UnderlineOffset, &st.Width, &st.Height, &st.MinWidth, &st.MinHeight, &st.MaxWidth, &st.MaxHeight,
		&st.Top, &st.Right, &st.Bottom, &st.Left, &st.FlexBasis, &st.BorderRadius, &st.ShapeMargin, &st.ScrollMargin, &st.ScrollPad, &st.Decoration.Thick, &st.TabSize} {
		*l = l.times(z)
	}
	for _, four := range [...]*[4]Length{&st.Margin, &st.Padding, &st.CornerRadius, &st.CornerTall} {
		for i := range four {
			four[i] = four[i].times(z)
		}
	}
	for i := range st.ContainSize {
		st.ContainSize[i] = st.ContainSize[i].times(z)
	}
	for _, s := range [...]*[]BoxShadow{&st.TextShadows, &st.BoxShadows} {
		*s = slices.Clone(*s)
		for i := range *s {
			b := &(*s)[i]
			b.OffsetX, b.OffsetY, b.Blur, b.Spread = b.OffsetX*z, b.OffsetY*z, b.Blur*z, b.Spread*z
		}
	}
	for _, s := range [...]*string{&st.Transform, &st.TransformOrigin, &st.ObjectPosition, &st.ShapeOutside, &st.GridTemplateCols, &st.GridTemplateRows, &st.GridAutoCols, &st.GridAutoRows} {
		*s = zoomText(*s, z, onlyPx)
	}
}

// zoomedBy is st as the parent of an element that is z times as large.
func (st *Style) zoomedBy(z float64) *Style {
	cp := *st
	cp.zoom(z)
	return &cp
}

func onlyPx(unit string) bool { return unit == "px" }

// zoomUnit reports whether a length with this unit in a style sheet grows with zoom
// by itself. Those by the font or the container have grown with that.
func zoomUnit(unit string) bool {
	switch unit {
	case "px", "cm", "mm", "in", "pt", "pc", "q", "rem", "rex", "rch", "rcap", "ric", "rlh":
		return true
	}
	if len(unit) > 1 && (unit[0] == 's' || unit[0] == 'l' || unit[0] == 'd') {
		unit = unit[1:]
	}
	switch unit {
	case "vw", "vh", "vi", "vb", "vmin", "vmax":
		return true
	}
	return false
}

// zoomText makes the lengths in s with such units z times as large, and the steps
// of matrices.
func zoomText(s string, z float64, of func(unit string) bool) string {
	if z == 1 || strings.IndexFunc(s, func(r rune) bool { return r >= '0' && r <= '9' }) < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(s) && s[j] != c {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			j = min(j+1, len(s))
			b.WriteString(s[i:j])
			i = j
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9':
			j := i
			for j < len(s) && (s[j] >= '0' && s[j] <= '9' || s[j] == '.') {
				j++
			}
			if k := j + 1; j < len(s) && s[j]|0x20 == 'e' && k < len(s) {
				if s[k] == '-' || s[k] == '+' {
					k++
				}
				if k < len(s) && s[k] >= '0' && s[k] <= '9' {
					for j = k; j < len(s) && s[j] >= '0' && s[j] <= '9'; j++ {
					}
				}
			}
			k := j
			for k < len(s) && isNameByte(s[k]) && s[k] != '-' {
				k++
			}
			if v, err := strconv.ParseFloat(s[i:j], 64); err == nil && of(strings.ToLower(s[j:k])) {
				b.WriteString(strconv.FormatFloat(v*z, 'f', -1, 64))
			} else {
				b.WriteString(s[i:j])
			}
			b.WriteString(s[j:k])
			i = k
		case isNameByte(c) || c == '#':
			j := i + 1
			for j < len(s) && isNameByte(s[j]) {
				j++
			}
			if c == '-' && j > i+1 && (s[i+1] >= '0' && s[i+1] <= '9') || c == '-' && i+1 < len(s) && s[i+1] == '.' { // the sign of a number
				b.WriteByte(c)
				i++
				continue
			}
			name := strings.ToLower(s[i:j])
			if j < len(s) && s[j] == '(' && (name == "url" || name == "matrix" || name == "matrix3d") {
				if end := strings.IndexByte(s[j:], ')'); end > 0 {
					in := s[j+1 : j+end]
					if name != "url" {
						in = zoomMatrix(in, z)
					}
					b.WriteString(s[i:j+1] + in + ")")
					i = j + end + 1
					continue
				}
			}
			b.WriteString(s[i:j])
			i = j
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// zoomMatrix makes the steps in the numbers of a matrix z times as far.
func zoomMatrix(s string, z float64) string {
	parts := strings.Split(s, ",")
	by := map[int]float64{4: z, 5: z}
	if len(parts) == 16 {
		by = map[int]float64{3: 1 / z, 7: 1 / z, 11: 1 / z, 12: z, 13: z, 14: z}
	} else if len(parts) != 6 {
		return s
	}
	for i, f := range by {
		if v, err := strconv.ParseFloat(strings.TrimSpace(parts[i]), 64); err == nil {
			parts[i] = " " + strconv.FormatFloat(v*f, 'f', -1, 64)
		}
	}
	return strings.Join(parts, ",")
}

// zoomWidths are the widths that words stand for.
var zoomWidths = map[string]float64{"thin": 1, "medium": 3, "thick": 5}

// zoomWinner is a declaration with its lengths made z times as large.
func (on *Screen) zoomWinner(id propID, w *winner, z float64) {
	v := w.val
	switch id {
	case propContent, propFontFamily, propZoom, propStrokeWidth, propDashArray, propDashOffset: // a drawing grows as a whole
		return
	case propFontSize:
		switch low := strings.ToLower(strings.TrimSpace(v)); low {
		case "xx-small", "x-small", "small", "medium", "large", "x-large", "xx-large", "xxx-large":
			v = strconv.FormatFloat(on.fontSize(low, 0), 'f', -1, 64) + "px"
		}
	case propBorderTopWidth, propBorderRightWidth, propBorderBottomWidth, propBorderLeftWidth, propOutlineWidth, propColumnRuleWidth:
		if px, ok := zoomWidths[strings.ToLower(strings.TrimSpace(v))]; ok {
			v = strconv.FormatFloat(px, 'f', -1, 64) + "px"
		}
	}
	if v = zoomText(v, z, zoomUnit); v != w.val {
		w.val, w.parsed = v, &declParsed{id: id, hasVar: true, inline: w.parsed.inline}
	}
}

// Computed is the value getComputedStyle gives for a property (CSSOM 9), with
// used the element's box, nil if it has none. It is "" for a property Gomium
// doesn't know.
func (st *Style) Computed(prop string, used *Used) string {
	if prop == "zoom" {
		return cssNumber(cmp.Or(st.ownZoom, 1))
	}
	v := st.zoomedText(prop, used)
	z := st.Zoomed()
	if z == 1 || v == "" || strings.HasPrefix(prop, "--") {
		return v
	}
	switch strings.TrimPrefix(prop, "-webkit-") {
	case "content", "font-family", "zoom", "color", "stroke-width", "stroke-dasharray", "stroke-dashoffset":
		return v
	}
	return roundPx(zoomText(v, 1/z, onlyPx))
}

// roundPx writes the numbers in s with six digits, as Blink does.
func roundPx(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		j := i
		for j < len(s) && (s[j] >= '0' && s[j] <= '9' || s[j] == '.') {
			j++
		}
		if j == i {
			b.WriteByte(s[i])
			i++
			continue
		}
		if v, err := strconv.ParseFloat(s[i:j], 64); err == nil && j-i > 6 {
			b.WriteString(cssNumber(v))
		} else {
			b.WriteString(s[i:j])
		}
		i = j
	}
	return b.String()
}
