package css

import (
	"strconv"
	"strings"
)

// ShapeText writes a value of clip-path or shape-outside as Chromium does:
// without the words and the sides that say nothing new, and the shape before
// the box it goes by. In a computed value places are lengths from the left and
// the top, and each rectangle is an inset().
func ShapeText(prop, val string, computed bool) string {
	var shape, box string
	for _, w := range tokenize(val) {
		switch low := strings.ToLower(w); low {
		case "margin-box", "border-box", "padding-box", "content-box", "fill-box", "stroke-box", "view-box":
			box = low
		default:
			if shape != "" {
				return val
			}
			shape = w
		}
	}
	open := strings.IndexByte(shape, '(')
	if open < 0 {
		return val
	}
	args, end := readParens(shape, open)
	if end != len(shape)-1 {
		return val
	}
	kind, out, ok := strings.ToLower(shape[:open]), "", false
	switch kind {
	case "circle", "ellipse":
		out, ok = roundText(kind, args, computed)
	case "inset", "rect", "xywh":
		out, ok = rectText(kind, args, computed)
	case "polygon":
		out, ok = polygonText(args, computed), true
	case "path":
		out, ok = pathText(args)
	}
	if !ok {
		return val
	}
	if usual := map[string]string{"clip-path": "border-box", "shape-outside": "margin-box"}[prop]; box != "" && box != usual {
		out += " " + box
	}
	return out
}

// partText is a length with its unit, and calculated if it can be.
func partText(s string, computed bool) string {
	if s == "0" {
		return "0px"
	}
	if strings.IndexByte(s, '(') >= 0 {
		if l, ok := parseLen(inPixels(s)); ok {
			if sum, ok := sumOf(l); ok {
				if s = sum.text(); !computed && !strings.HasPrefix(s, "calc(") {
					s = "calc(" + s + ")"
				}
			}
		}
	}
	return s
}

var fixedUnits = map[string]float64{"in": 96, "cm": 96 / 2.54, "mm": 96 / 25.4, "q": 96 / 101.6, "pt": 96.0 / 72, "pc": 16}

// inPixels writes the inches, points and so on of a calculation in pixels.
func inPixels(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); {
		n := 0
		if i == 0 || !nameByte(s[i-1]) {
			n = numberLen(s[i:])
		}
		if n == 0 {
			out.WriteByte(s[i])
			i++
			continue
		}
		end := i + n
		for end < len(s) && (s[end] >= 'a' && s[end] <= 'z' || s[end] >= 'A' && s[end] <= 'Z') {
			end++
		}
		if by, ok := fixedUnits[strings.ToLower(s[i+n:end])]; ok {
			out.WriteString("(" + s[i:i+n] + "px * " + strconv.FormatFloat(by, 'f', -1, 64) + ")")
		} else {
			out.WriteString(s[i:end])
		}
		i = end
	}
	return out.String()
}

// fromEnd is where something is that ends s before the far side.
func fromEnd(s string) string {
	l, ok := parseLen(s)
	if ok {
		if sum, ok := sumOf(l); ok {
			return lengthSum{px: -sum.px, percent: 100 - sum.percent, percents: true}.text()
		}
	}
	return "calc(100% - " + s + ")"
}

func roundText(kind, args string, computed bool) (string, bool) {
	var size, at []string
	placed := false
	for _, w := range topFields(args) {
		switch {
		case w == "at" && !placed:
			placed = true
		case placed:
			at = append(at, w)
		default:
			size = append(size, w)
		}
	}
	usual := true
	for i, w := range size {
		usual = usual && w == "closest-side"
		size[i] = partText(w, computed)
	}
	if usual {
		size = nil
	}
	if placed {
		x, y, ok := placeText(at, computed)
		if !ok {
			return "", false
		}
		size = append(size, "at", x, y)
	}
	return kind + "(" + strings.Join(size, " ") + ")", true
}

// placeText is a position of one, two or four words, first across.
func placeText(at []string, computed bool) (x, y string, ok bool) {
	across := func(w string) bool { return w == "left" || w == "right" }
	down := func(w string) bool { return w == "top" || w == "bottom" }
	switch len(at) {
	case 1:
		if x, y = at[0], "center"; down(x) {
			x, y = y, x
		}
	case 2:
		if x, y = at[0], at[1]; down(x) || across(y) {
			x, y = y, x
		}
	case 4:
		if down(at[0]) {
			at = []string{at[2], at[3], at[0], at[1]}
		}
		if !across(at[0]) || !down(at[2]) {
			return "", "", false
		}
		a, b := partText(at[1], computed), partText(at[3], computed)
		if !computed {
			return at[0] + " " + a, at[2] + " " + b, true
		}
		if at[0] == "right" {
			a = fromEnd(a)
		}
		if at[2] == "bottom" {
			b = fromEnd(b)
		}
		return a, b, true
	default:
		return "", "", false
	}
	if down(x) || across(y) {
		return "", "", false
	}
	word := func(w string) string {
		if computed {
			switch w {
			case "left", "top":
				return "0%"
			case "center":
				return "50%"
			case "right", "bottom":
				return "100%"
			}
		}
		return partText(w, computed)
	}
	return word(x), word(y), true
}

func rectText(kind, args string, computed bool) (string, bool) {
	var at, round []string
	rounded := false
	for _, w := range topFields(strings.ReplaceAll(args, "/", " / ")) {
		switch {
		case w == "round" && !rounded:
			rounded = true
		case rounded:
			round = append(round, partText(w, computed))
		default:
			at = append(at, partText(w, computed))
		}
	}
	if len(at) == 0 || len(at) > 4 || kind != "inset" && len(at) != 4 || rounded && len(round) == 0 {
		return "", false
	}
	if computed && kind != "inset" {
		if kind == "xywh" {
			x, w, y, h := at[0], at[2], at[1], at[3]
			at = []string{y, fromEnd(sumText(x, w)), fromEnd(sumText(y, h)), x}
		} else {
			for i, w := range at {
				if w == "auto" {
					at[i] = "0%"
				} else if i == 1 || i == 2 {
					at[i] = fromEnd(w)
				}
			}
		}
		kind = "inset"
	}
	if kind == "inset" {
		at = fewer(at)
	}
	wide, tall := round, []string(nil)
	for i, w := range round {
		if w == "/" {
			wide, tall = round[:i], round[i+1:]
			break
		}
	}
	out := strings.Join(at, " ")
	across, down := strings.Join(fewer(wide), " "), strings.Join(fewer(tall), " ")
	if down != "" && down != across {
		out += " round " + across + " / " + down
	} else if across != "" && across != "0px" {
		out += " round " + across
	}
	return kind + "(" + out + ")", true
}

func sumText(a, b string) string {
	l, ok := parseLen("calc(" + a + " + " + b + ")")
	if ok {
		if sum, ok := sumOf(l); ok {
			return sum.text()
		}
	}
	return "calc(" + a + " + " + b + ")"
}

// fewer leaves out the sides that are as the ones across from them.
func fewer(at []string) []string {
	for n := len(at); n > 1 && at[n-1] == at[max(0, n-3)]; n-- {
		at = at[:n-1]
	}
	return at
}

func polygonText(args string, computed bool) string {
	points := splitTopCommas(args)
	if len(points) == 0 {
		return "polygon()"
	}
	for i, p := range points {
		at := topFields(p)
		for j := range at {
			at[j] = partText(at[j], computed)
		}
		points[i] = strings.Join(at, " ")
	}
	points[0] = strings.TrimSpace(strings.TrimPrefix(points[0], "nonzero"))
	if computed && strings.HasSuffix(points[0], "round 0px") {
		points[0] = strings.TrimSpace(strings.TrimSuffix(points[0], "round 0px"))
	}
	if points[0] == "" {
		points = points[1:]
	}
	return "polygon(" + strings.Join(points, ", ") + ")"
}

func pathText(args string) (string, bool) {
	rule, d := "", strings.TrimSpace(args)
	if i := strings.IndexAny(d, `"',`); i > 0 && d[i] == ',' {
		rule, d = strings.ToLower(strings.TrimSpace(d[:i])), strings.TrimSpace(d[i+1:])
	}
	if len(d) < 2 || d[0] != '"' && d[0] != '\'' || d[len(d)-1] != d[0] {
		return "", false
	}
	if d = pathWords(d[1 : len(d)-1]); d == "" {
		return "", false
	}
	if rule == "evenodd" {
		return `path(evenodd, "` + d + `")`, true
	}
	return `path("` + d + `")`, true
}

// pathWords is the data of a path with a letter for each of its parts, and a
// space between its words. It is empty for data that isn't a path's.
func pathWords(d string) string {
	takes := map[byte]int{'m': 2, 'l': 2, 't': 2, 'h': 1, 'v': 1, 'c': 6, 's': 4, 'q': 4, 'a': 7, 'z': 0}
	var out []string
	skip := func() {
		for d != "" && strings.IndexByte(" \t\r\n\f,", d[0]) >= 0 {
			d = d[1:]
		}
	}
	for skip(); d != ""; skip() {
		letter := d[0]
		n, ok := takes[letter|0x20]
		if !ok || len(out) == 0 && letter|0x20 != 'm' {
			return ""
		}
		d = d[1:]
		for first := true; ; first = false {
			if skip(); !first && (n == 0 || d == "" || numberLen(d) == 0) {
				break
			}
			out = append(out, string(letter))
			for i := range n {
				skip()
				size := numberLen(d)
				if letter|0x20 == 'a' && (i == 3 || i == 4) { // flags need no space after them
					if size = 1; d == "" || d[0] != '0' && d[0] != '1' {
						size = 0
					}
				}
				if size == 0 {
					return ""
				}
				if v, err := strconv.ParseFloat(d[:size], 64); err == nil {
					out = append(out, cssNumber(v))
				} else {
					out = append(out, d[:size])
				}
				d = d[size:]
			}
			if letter == 'm' {
				letter = 'l'
			} else if letter == 'M' {
				letter = 'L'
			}
		}
	}
	return strings.Join(out, " ")
}

// wholeShape writes what the computed value of a shape leaves out, so that two
// of them can be mixed.
func wholeShape(v string) string {
	open := strings.IndexByte(v, '(')
	if open < 0 {
		return v
	}
	args, end := readParens(v, open)
	if end < 0 {
		return v
	}
	four := func(at []string) string {
		for i := len(at); i < 4; i++ { // the right one stands for the left, else the first for all
			at = append(at, at[max(0, i-2)])
		}
		return strings.Join(at, " ")
	}
	switch v[:open] {
	case "inset":
		args, round, rounded := strings.Cut(args, " round ")
		if !rounded {
			round = "0px"
		}
		wide, tall, ok := strings.Cut(round, "/")
		if !ok {
			tall = wide
		}
		at, across, down := topFields(args), topFields(wide), topFields(tall)
		if len(at) == 0 || len(across) == 0 || len(down) == 0 {
			return v
		}
		return "inset(" + four(at) + " round " + four(across) + " / " + four(down) + v[end:]
	case "polygon":
		points := splitTopCommas(args)
		rule := ""
		if len(points) > 0 && points[0] == "evenodd" {
			rule, points = "evenodd ", points[1:]
		}
		if len(points) == 0 {
			return v
		}
		head := topFields(points[0])
		switch {
		case len(head) == 0:
			return v
		case head[0] == "evenodd":
			return v
		case head[0] != "round":
			points = append([]string{"round 0px"}, points...)
		}
		return "polygon(" + rule + strings.Join(points, ", ") + v[end:]
	}
	return v
}

// addShapes is the shape b with the lengths of a added, or b alone if they
// aren't of one kind.
func (st Step) addShapes(prop, a, b string) string {
	if strings.Contains(a, "-side") || strings.Contains(b, "-side") || strings.HasPrefix(b, "path(") {
		return b
	}
	mid, ok := st.mixRest(prop, a, b, 0.5, false)
	if !ok {
		return b
	}
	var none strings.Builder // mid with every length nothing
	for i := 0; i < len(mid); {
		n := 0
		if i == 0 || !nameByte(mid[i-1]) || mid[i-1] == '-' {
			n = numberLen(mid[i:])
		}
		if n == 0 {
			none.WriteByte(mid[i])
			i++
			continue
		}
		none.WriteByte('0')
		i += n
	}
	if sum, ok := st.mixRest(prop, none.String(), mid, 2, false); ok {
		return sum
	}
	return b
}

// absolutePath is a path("...") as pathText writes it with every place told from
// the corner instead of from the place before.
func absolutePath(v string) string {
	open := strings.IndexByte(v, '"')
	if open < 0 || !strings.HasSuffix(v, `")`) {
		return v
	}
	at := strings.Fields(v[open+1 : len(v)-2])
	var x, y, fromX, fromY float64
	for i := 0; i < len(at); {
		letter := at[i][0]
		end := i + 1
		for end < len(at) && (at[end][0] < 'A' || at[end][0] > 'z') {
			end++
		}
		args := at[i+1 : end]
		relative := letter >= 'a'
		at[i] = strings.ToUpper(at[i])
		first := 0
		if letter|0x20 == 'a' {
			first = 5
		}
		beginX, beginY := x, y
		for k := first; k < len(args); k++ {
			f, err := strconv.ParseFloat(args[k], 64)
			if err != nil {
				return v
			}
			down := (k-first)%2 == 1 || letter|0x20 == 'v'
			if relative && down {
				f += beginY
			} else if relative {
				f += beginX
			}
			args[k] = cssNumber(f)
			if down { // the last ones are where it ends
				y = f
			} else {
				x = f
			}
		}
		switch letter | 0x20 {
		case 'm':
			fromX, fromY = x, y
		case 'z':
			x, y = fromX, fromY
		}
		i = end
	}
	return v[:open+1] + strings.Join(at, " ") + `")`
}
