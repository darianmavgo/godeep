package css

import (
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// SVGStyle is how the shapes of an svg are painted, as written: a color, none,
// currentcolor or a url. What isn't set is empty. All of it inherits, so
// elements share one SVGStyle until a rule changes something.
type SVGStyle struct {
	Fill, Stroke, StrokeWidth, FillOpacity, StrokeOpacity          string
	LineCap, LineJoin, MiterLimit, DashArray, DashOffset, FillRule string
}

// svgAttrs are the properties that are also attributes of svg elements.
var svgAttrs = [...]string{"fill", "stroke", "stroke-width", "fill-opacity", "stroke-opacity",
	"stroke-linecap", "stroke-linejoin", "stroke-miterlimit", "stroke-dasharray", "stroke-dashoffset", "fill-rule"}

// svgText are more attributes of svg elements that are properties, of any
// element.
var svgText = [...]string{"color", "font-size", "font-family", "font-weight", "font-style", "letter-spacing", "visibility", "display", "opacity", "filter", "pointer-events"}

// SVGAttr reports whether SVGStyle has the property an attribute sets.
func SVGAttr(name string) bool {
	for _, a := range svgAttrs {
		if a == name {
			return true
		}
	}
	return false
}

func (s *SVGStyle) field(id propID) *string {
	switch id {
	case propFill:
		return &s.Fill
	case propStroke:
		return &s.Stroke
	case propStrokeWidth:
		return &s.StrokeWidth
	case propFillOpacity:
		return &s.FillOpacity
	case propLineCap:
		return &s.LineCap
	case propLineJoin:
		return &s.LineJoin
	case propMiterLimit:
		return &s.MiterLimit
	case propDashArray:
		return &s.DashArray
	case propDashOffset:
		return &s.DashOffset
	case propFillRule:
		return &s.FillRule
	}
	return &s.StrokeOpacity
}

// Each calls f with every property that is set.
func (s *SVGStyle) Each(f func(name, value string)) {
	if s == nil {
		return
	}
	for _, name := range svgAttrs {
		if v := *s.field(propByName[name]); v != "" {
			f(name, v)
		}
	}
}

// Get is the value of a property, or "" if it isn't set.
func (s *SVGStyle) Get(name string) string {
	if s == nil {
		return ""
	}
	return *s.field(propByName[name])
}

func (s *SVGStyle) equal(o *SVGStyle) bool {
	return s == o || s != nil && o != nil && *s == *o
}

// setSVG gives st its own SVGStyle with one property changed.
func (st *Style) setSVG(id propID, val string) {
	var own SVGStyle
	if st.SVG != nil {
		own = *st.SVG
	}
	val = strings.TrimSpace(val)
	if low := strings.ToLower(val); !strings.HasPrefix(low, "url(") {
		val = low
		if id == propFill || id == propStroke {
			if isSchemeDependentColor(low) {
				if c, current, ok := parsePlainColor(low, st.UsedDarkScheme, st.Color); ok && current {
					val = "currentcolor"
				} else if ok {
					val = "rgba(" + strconv.Itoa(int(c.R)) + ", " + strconv.Itoa(int(c.G)) + ", " + strconv.Itoa(int(c.B)) + ", " + strconv.FormatFloat(float64(c.A)/255, 'g', 4, 64) + ")"
				}
			}
		}
	}
	if val == "" || *own.field(id) == val {
		return
	}
	*own.field(id) = val
	st.SVG = &own
}

// svgElement reports whether the attributes of n that SVGStyle knows count.
func svgElement(n *dom.Node) bool {
	switch n.Tag {
	case "svg", "g", "path", "circle", "ellipse", "rect", "line", "polyline", "polygon", "text", "tspan", "use", "symbol", "defs":
		return true
	}
	return false
}

// A script that sets one of these attributes changes the style too.
func init() {
	for _, a := range svgText {
		alwaysAttrs[a] |= useSelf
	}
}

// shapeSides are the attributes of svg shapes that are properties too and lengths.
var shapeSides = map[string][]string{
	"rect": {"x", "y", "rx", "ry"}, "circle": {"cx", "cy", "r"}, "ellipse": {"cx", "cy", "rx", "ry"},
	"image": {"x", "y"}, "svg": {"x", "y"}, "use": {"x", "y"},
}

// ShapeSides calls f with the sides of the svg shape n, whose style is st, that a rule or
// its style attribute sets and that count before its attributes, in the order of names.
func (s *Styler) ShapeSides(n *dom.Node, st *Style, f func(name, value string)) {
	sides := shapeSides[n.Tag]
	if s == nil || st == nil || sides == nil || n.NS == "" {
		return
	}
	of := s.of(n)
	if of == nil {
		return
	}
	index, inline := of.rs.declIndex(), s.on.inline(n)
	for _, name := range sides {
		if len(index[name]) == 0 && !strings.Contains(inline, name) {
			continue
		}
		if _, _, found := s.declaredValue(n, "", name); !found {
			continue
		}
		if v := s.Computed(n, "", st, name, nil); v != "" && v != "auto" {
			f(name, v)
		}
	}
}
