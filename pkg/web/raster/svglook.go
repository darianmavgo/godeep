package skia

import (
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// svgLook is what elements inherit about how lines and shapes are drawn.
type svgLook struct {
	cap, join string
	miter     float64
	dash      []float64
	offset    float64
	evenOdd   bool
}

func (l svgLook) with(attrs map[string]string) svgLook {
	if v := strings.ToLower(attrs["stroke-linecap"]); v != "" && v != "inherit" {
		l.cap = v
	}
	if v := strings.ToLower(attrs["stroke-linejoin"]); v != "" && v != "inherit" {
		l.join = v
	}
	if v, err := strconv.ParseFloat(attrs["stroke-miterlimit"], 64); err == nil && v >= 1 {
		l.miter = v
	}
	if v := strings.ToLower(attrs["stroke-dasharray"]); v == "none" {
		l.dash = nil
	} else if v != "" && v != "inherit" {
		l.dash = parseSVGNums(strings.ReplaceAll(v, "px", " "))
	}
	if v := attrs["stroke-dashoffset"]; v != "" && v != "inherit" {
		l.offset = parseSVGLen(v)
	}
	switch strings.ToLower(attrs["fill-rule"]) {
	case "evenodd":
		l.evenOdd = true
	case "nonzero":
		l.evenOdd = false
	}
	return l
}

func (l svgLook) pen(width float64) svgPen {
	return svgPen{width: width, miter: l.miter, cap: l.cap, join: l.join, dash: l.dash, offset: l.offset}
}

// svgOutline is the outline of a shape in its own units, of which each is k
// pixels.
func svgOutline(tag string, attrs map[string]string, k float64) []subpath {
	num := func(name string) float64 { return parseSVGLen(attrs[name]) }
	switch tag {
	case "rect":
		w, h := num("width"), num("height")
		if w <= 0 || h <= 0 {
			return nil
		}
		rx, ry := num("rx"), num("ry")
		if attrs["rx"] == "" || attrs["rx"] == "auto" {
			rx = ry
		} else if attrs["ry"] == "" || attrs["ry"] == "auto" {
			ry = rx
		}
		return []subpath{{roundedRect(num("x"), num("y"), w, h, rx, ry, k), true}}
	case "circle", "ellipse":
		rx, ry := num("r"), num("r")
		if tag == "ellipse" {
			rx, ry = num("rx"), num("ry")
		}
		if rx <= 0 || ry <= 0 {
			return nil
		}
		return []subpath{{roundedRect(num("cx")-rx, num("cy")-ry, 2*rx, 2*ry, rx, ry, k), true}}
	case "line":
		return []subpath{{pts: [][2]float64{{num("x1"), num("y1")}, {num("x2"), num("y2")}}}}
	case "polyline", "polygon":
		nums := parseSVGNums(attrs["points"])
		var pts [][2]float64
		for i := 0; i+1 < len(nums); i += 2 {
			pts = append(pts, [2]float64{nums[i], nums[i+1]})
		}
		if len(pts) < 2 {
			return nil
		}
		return []subpath{{pts, tag == "polygon"}}
	}
	d := attrs["d"]
	if in, ok := strings.CutPrefix(d, "path("); ok { // as a style sheet says it
		d = strings.Trim(strings.TrimSpace(strings.TrimSuffix(in, ")")), "\"'")
	}
	return flattenSVGPath(d, k)
}

// bounds is x, y, width and height of subs.
func bounds(subs []subpath) [4]float64 {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, s := range subs {
		for _, p := range s.pts {
			x0, x1 = min(x0, p[0]), max(x1, p[0])
			y0, y1 = min(y0, p[1]), max(y1, p[1])
		}
	}
	return [4]float64{x0, y0, x1 - x0, y1 - y0}
}

// stop adds a <stop> to g.
func (g *svgGradient) stop(attrs map[string]string, current color.NRGBA) {
	raw := attrs["offset"]
	at := parseSVGLen(raw)
	if v, ok := strings.CutSuffix(raw, "%"); ok {
		at = parseSVGLen(v) / 100
	}
	at = clamp01(at)
	if n := len(g.stops); n > 0 {
		at = max(at, g.stops[n-1].at)
	}
	c := color.NRGBA{A: 255}
	if raw := attrs["stop-color"]; strings.EqualFold(raw, "currentcolor") {
		c = current
	} else if raw != "" {
		c, _ = parseSVGColor(raw)
	}
	if v := attrs["stop-opacity"]; v != "" {
		op := parseSVGLen(v)
		if p, ok := strings.CutSuffix(v, "%"); ok {
			op = parseSVGLen(p) / 100
		}
		c.A = uint8(math.Round(float64(c.A) * clamp01(op)))
	}
	g.stops = append(g.stops, svgStop{at, c})
}

// svgSheet are the rules in the <style> elements of an svg.
type svgSheet struct {
	text  string
	rules []css.Rule
}

func (s *svgSheet) add(text string) {
	s.text += text
	s.rules = css.Parse(s.text, css.OriginAuthor, nil)
	sort.SliceStable(s.rules, func(i, j int) bool {
		a, b := s.rules[i].Spec, s.rules[j].Spec
		for k := range a {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return false
	})
}

// apply sets the attributes that the rules matching el are about.
func (s *svgSheet) apply(el *dom.Node, attrs map[string]string) {
	for i := range s.rules {
		r := &s.rules[i]
		if r.Media != "" || r.Sel.PseudoElem != "" || !r.Matches(el) {
			continue
		}
		for _, d := range r.Decls {
			attrs[d.Prop] = d.Value
		}
	}
}
