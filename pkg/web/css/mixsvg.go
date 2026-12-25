package css

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
)

// addSVG adds how the shapes of an svg are painted to what can be animated.
// Their values are kept as written.
func addSVG(add func(string, func(a, b *Style) bool, func(out, a, b *Style, k float64)), plus func(func(out, under, by *Style))) {
	prop := func(name, initial string, mix func(a, b string, sa, sb *Style, k float64) (string, bool)) {
		of := func(s *Style) string {
			if v := s.SVG.Get(name); v != "" {
				return v
			}
			return initial
		}
		add(name, func(a, b *Style) bool {
			if of(a) == of(b) {
				return false
			}
			_, ok := mix(of(a), of(b), a, b, 0.5)
			return ok
		}, func(out, a, b *Style, k float64) {
			v, ok := mix(of(a), of(b), a, b, k)
			if !ok { // changes half way
				if v = of(a); k >= 0.5 {
					v = of(b)
				}
			}
			out.setSVG(propByName[name], v)
		})
		if strings.HasSuffix(name, "opacity") || name == "stroke-width" || name == "stroke-dashoffset" {
			plus(func(out, under, by *Style) {
				x, ok := svgNumber(of(under))
				y, ok2 := svgNumber(of(by))
				v := of(by)
				if ok && ok2 {
					v = strconv.FormatFloat(x+y, 'f', -1, 64)
				}
				out.setSVG(propByName[name], v)
			})
		}
	}
	paint := func(a, b string, sa, sb *Style, k float64) (string, bool) {
		ca, ok := svgColor(a, sa)
		cb, ok2 := svgColor(b, sb)
		if !ok || !ok2 || k == 0 || k == 1 {
			return "", false
		}
		c := mixColor(ca, cb, k)
		return fmt.Sprintf("rgba(%d, %d, %d, %g)", c.R, c.G, c.B, float64(c.A)/255), true
	}
	number := func(a, b string, _, _ *Style, k float64) (string, bool) {
		x, ok := svgNumber(a)
		y, ok2 := svgNumber(b)
		return strconv.FormatFloat(mixed(x, y, k), 'f', -1, 64), ok && ok2
	}
	prop("fill", "#000", paint)
	prop("stroke", "none", paint)
	prop("stroke-width", "1", number)
	prop("fill-opacity", "1", number)
	prop("stroke-opacity", "1", number)
	prop("stroke-dashoffset", "0", number)
	prop("stroke-dasharray", "none", func(a, b string, _, _ *Style, k float64) (string, bool) {
		x, ok := svgNumbers(a)
		y, ok2 := svgNumbers(b)
		if !ok || !ok2 || len(x)*len(y) > 64 {
			return "", false
		}
		n := len(x)
		for n%len(y) != 0 {
			n += len(x)
		}
		out := make([]string, n)
		for i := range out {
			out[i] = strconv.FormatFloat(max(0, mixed(x[i%len(x)], y[i%len(y)], k)), 'f', -1, 64) + "px"
		}
		return strings.Join(out, ", "), true
	})
}

func svgNumber(s string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(s), "px"), 64)
	return f, err == nil
}

func svgNumbers(s string) (out []float64, ok bool) {
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' }) {
		f, ok := svgNumber(w)
		if !ok {
			return nil, false
		}
		out = append(out, f)
	}
	return out, len(out) > 0
}

func svgColor(s string, st *Style) (color.NRGBA, bool) {
	c, current, ok := parsePlainColor(s, st.UsedDarkScheme, st.Color)
	if current {
		return st.Color, true
	}
	return c, ok
}
