package css

import (
	"math"
	"strconv"
	"strings"
)

// MediaQueries are the queries of a list, each as scripts get it.
func MediaQueries(s string) []string {
	var out []string
	for _, q := range parseMedia(s) {
		out = append(out, q.String())
	}
	return out
}

// Sizes is how wide a picture is by an attribute sizes, in pixels: the first length
// whose condition holds, or the width of the window. What auto gives is for the page
// to know (Blink's SizesAttributeParser).
func (on Screen) Sizes(sizes string) float64 {
	for _, part := range mediaParts(stripComments(sizes)) {
		part = trimCSS(part)
		r := &mediaReader{s: part}
		if c := r.condition(true); c == nil || c.on(&on) != yes {
			r.s = part // a length without a condition
		}
		if f, err := strconv.ParseFloat(r.s, 64); err == nil && f == 0 { // also +0 and -0
			return 0
		}
		l, ok := ParseLength(r.s)
		if !ok || l.Unit == UnitAuto || l.Unit == UnitNumber && l.Value != 0 {
			continue
		}
		v, ok := ResolveViewport(l, on.medium(), on.W, on.W, on.H)
		if !ok || v >= 1<<25-1 || math.IsNaN(v) || strings.Contains(r.s, "%") {
			continue
		}
		if strings.HasSuffix(r.s, ")") {
			v = max(v, 0)
		}
		if v >= 0 {
			return v
		}
	}
	return on.W
}
