package css

import (
	"math"
	"strings"
)

// ClipShape is the part of a box, with what is in it, that can be seen.
type ClipShape struct {
	kind   string // rect, inset, circle, ellipse or polygon
	at     [4]Length
	round  [4]Length // the corners of an inset across, and tall down
	tall   [4]Length
	far    [2]bool // a circle or an ellipse goes to the farthest side, not the closest
	points [][2]Length
	// Path is the d of an SVG path that is the shape instead, in pixels, and
	// Ref the id of the <clipPath> that is.
	Path, Ref string
	EvenOdd   bool // which part of lines that cross is inside

	written string // of clip-path
}

// parseClip reads clip, which counts from the top left corner.
func parseClip(val string) *ClipShape {
	fn, args, ok := strings.Cut(strings.ToLower(strings.TrimSpace(val)), "(")
	if !ok || fn != "rect" || !strings.HasSuffix(args, ")") {
		return nil
	}
	parts := tokenize(strings.ReplaceAll(strings.TrimSuffix(args, ")"), ",", " "))
	if len(parts) != 4 {
		return nil
	}
	c := &ClipShape{kind: fn}
	for i, p := range parts {
		if c.at[i], ok = parseLen(p); !ok {
			return nil
		}
	}
	return c
}

// parseClipPath reads the basic shapes of clip-path, nil for others.
func parseClipPath(val string) *ClipShape {
	written := strings.TrimSpace(ShapeText("clip-path", val, true))
	val = strings.ToLower(written)
	open := strings.IndexByte(val, '(')
	if open < 0 {
		return nil
	}
	args, end := readParens(val, open)
	if end < 0 {
		return nil
	}
	c := &ClipShape{kind: val[:open], written: written}
	lengths := func(s string, to []Length) bool {
		for i, p := range tokenize(s) {
			if i >= len(to) {
				return false
			}
			l, ok := positionLength(p)
			if !ok {
				return false
			}
			to[i] = l
		}
		return true
	}
	switch c.kind {
	case "inset":
		edges, round, _ := strings.Cut(args, "round")
		sides := boxSides(edges)
		if sides == nil {
			return nil
		}
		for i, s := range sides {
			l, ok := parseLen(s)
			if !ok {
				return nil
			}
			c.at[i] = l
		}
		round, tall, apart := strings.Cut(round, "/")
		if sides = boxSides(round); sides != nil {
			for i, s := range sides {
				c.round[i], _ = parseLen(s)
			}
		}
		if c.tall = c.round; apart {
			if sides = boxSides(tall); sides == nil {
				return nil
			}
			for i, s := range sides {
				c.tall[i], _ = parseLen(s)
			}
		}
	case "circle", "ellipse":
		size, at, placed := strings.Cut(" "+args, " at ")
		c.at = [4]Length{{Unit: UnitAuto}, {Unit: UnitAuto}, {Unit: UnitPercent, Value: 50}, {Unit: UnitPercent, Value: 50}}
		for i, p := range tokenize(size) {
			if i > 1 {
				return nil
			}
			switch p {
			case "farthest-side":
				c.far[i] = true
				continue
			case "closest-side":
				continue
			}
			l, ok := parseLen(p)
			if !ok {
				return nil
			}
			c.at[i] = l
		}
		if placed && !lengths(at, c.at[2:]) {
			return nil
		}
	case "url":
		id, ok := strings.CutPrefix(strings.Trim(strings.TrimSpace(written[open+1:end]), `"'`), "#")
		if !ok || id == "" {
			return nil
		}
		c.Ref = id
	case "path":
		d := strings.TrimSpace(written[open+1 : end])
		rule, _, _ := strings.Cut(args, ",")
		c.EvenOdd = strings.TrimSpace(rule) == "evenodd"
		if at := strings.IndexAny(d, `"'`); at >= 0 && d[len(d)-1] == d[at] && at < len(d)-1 {
			c.Path = strings.TrimSpace(d[at+1 : len(d)-1])
		}
		if c.Path == "" {
			return nil
		}
	case "polygon":
		for i, p := range splitTopCommas(args) {
			if p = strings.TrimSpace(p); i == 0 && (p == "nonzero" || p == "evenodd") {
				c.EvenOdd = p == "evenodd"
				continue
			}
			var pt [2]Length
			if !lengths(p, pt[:]) {
				return nil
			}
			c.points = append(c.points, pt)
		}
		if len(c.points) < 3 {
			return nil
		}
	default:
		return nil
	}
	return c
}

// readParens is what stands in the parentheses that open at i, and where they
// close, -1 if they don't.
func readParens(s string, i int) (string, int) {
	depth := 0
	for j := i; j < len(s); j++ {
		switch s[j] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return s[i+1 : j], j
			}
		}
	}
	return "", -1
}

func positionLength(s string) (Length, bool) {
	switch s {
	case "left", "top":
		return Length{Unit: UnitPx}, true
	case "center":
		return Length{Unit: UnitPercent, Value: 50}, true
	case "right", "bottom":
		return Length{Unit: UnitPercent, Value: 100}, true
	}
	return parseLen(s)
}

// Within is the shape in a w by h box: a rectangle with round corners, or,
// for a polygon, the rectangle around the points.
func (c *ClipShape) Within(w, h, font float64) (x0, y0, x1, y1 float64, radii [8]float64, points [][2]float64) {
	size := func(l Length, base float64) float64 {
		v, _ := Resolve(l, font, base)
		return v
	}
	switch c.kind {
	case "rect":
		x1, y1 = w, h
		for i, to := range []*float64{&y0, &x1, &y1, &x0} {
			if c.at[i].Unit != UnitAuto {
				*to = size(c.at[i], 0)
			}
		}
	case "path", "url":
		x1, y1 = w, h
	case "inset":
		x0, y0, x1, y1 = size(c.at[3], w), size(c.at[0], h), w-size(c.at[1], w), h-size(c.at[2], h)
		for i, l := range c.round {
			radii[i], radii[i+4] = size(l, w), size(c.tall[i], h)
		}
	case "circle", "ellipse":
		cx, cy := size(c.at[2], w), size(c.at[3], h)
		rx, ry := c.reaches(math.Abs(cx), math.Abs(w-cx), 0), c.reaches(math.Abs(cy), math.Abs(h-cy), 1)
		if c.kind == "circle" {
			if c.far[0] {
				rx = max(rx, math.Abs(cy), math.Abs(h-cy))
			} else {
				rx = min(rx, ry)
			}
			if c.at[0].Unit != UnitAuto {
				rx = size(c.at[0], math.Hypot(w, h)/math.Sqrt2)
			}
			ry = rx
		} else {
			if c.at[0].Unit != UnitAuto {
				rx = size(c.at[0], w)
			}
			if c.at[1].Unit != UnitAuto {
				ry = size(c.at[1], h)
			}
		}
		x0, y0, x1, y1 = cx-rx, cy-ry, cx+rx, cy+ry
		if rx != ry {
			const steps = 64
			for i := range steps {
				sin, cos := math.Sincos(2 * math.Pi * float64(i) / steps)
				points = append(points, [2]float64{cx + rx*cos, cy + ry*sin})
			}
			return
		}
		radii = [8]float64{rx, rx, rx, rx, rx, rx, rx, rx}
	case "polygon":
		x0, y0, x1, y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, p := range c.points {
			x, y := size(p[0], w), size(p[1], h)
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
			points = append(points, [2]float64{x, y})
		}
	}
	return
}

// reaches is the radius of an ellipse on an axis whose sides are a and b away.
func (c *ClipShape) reaches(a, b float64, axis int) float64 {
	if c.far[axis] {
		return max(a, b)
	}
	return min(a, b)
}
