package skia

import (
	"image"
	"math"
	"strconv"
	"strings"
)

// Natural is what a picture says of its size in CSS pixels
// (SVGImage::GetNaturalDimensions). A drawing can leave parts of that open.
type Natural struct {
	W, H       float64
	HasW, HasH bool
	Ratio      float64 // of the width to the height, 0 if it has none
}

// NaturalOf is that of img, whose file has density pixels for a CSS pixel; 0
// is one.
func NaturalOf(img image.Image, density float64) Natural {
	if density <= 0 {
		density = 1
	}
	if s, ok := img.(*SVG); ok {
		n := s.natural
		n.W, n.H = n.W/density, n.H/density
		return n
	}
	b := img.Bounds()
	n := Natural{W: float64(b.Dx()) / density, H: float64(b.Dy()) / density, HasW: true, HasH: true}
	if b.Dy() > 0 {
		n.Ratio = float64(b.Dx()) / float64(b.Dy())
	}
	return n
}

// Size is the size of the picture where nothing else says one: what it leaves
// open is that of a box of 300 by 150.
func (n Natural) Size() (w, h float64) {
	switch {
	case n.HasW && n.HasH:
		return n.W, n.H
	case n.HasW && n.Ratio > 0:
		return n.W, n.W / n.Ratio
	case n.HasH && n.Ratio > 0:
		return n.H * n.Ratio, n.H
	case n.HasW:
		return n.W, 150
	case n.HasH:
		return 300, n.H
	case n.Ratio > 2:
		return 300, 300 / n.Ratio
	case n.Ratio > 0:
		return 150 * n.Ratio, 150
	}
	return 300, 150
}

// naturalSVG reads it from the start tag of a drawing, in lower case.
func naturalSVG(tag string) (n Natural) {
	n.W, n.HasW = svgLength(tagAttr(tag, "width"))
	n.H, n.HasH = svgLength(tagAttr(tag, "height"))
	if n.HasW && n.HasH {
		if n.W > 0 && n.H > 0 {
			n.Ratio = n.W / n.H
		}
		return n
	}
	if vb := parseSVGNums(tagAttr(tag, "viewbox")); len(vb) == 4 && vb[2] > 0 && vb[3] > 0 {
		n.Ratio = vb[2] / vb[3]
	}
	return n
}

// svgLength reads a width or height, which doesn't count in percent or below 0.
func svgLength(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasSuffix(s, "%") {
		return 0, false
	}
	end := len(s)
	for end > 0 && (s[end-1] < '0' || s[end-1] > '9') && s[end-1] != '.' {
		end--
	}
	v, err := strconv.ParseFloat(s[:end], 64)
	k, ok := map[string]float64{"": 1, "px": 1, "pt": 96.0 / 72, "pc": 16, "in": 96, "cm": 96 / 2.54, "mm": 96 / 25.4, "q": 96 / 101.6, "em": 16, "rem": 16, "ex": 8, "ch": 8}[s[end:]]
	if err != nil || !ok || v < 0 || math.IsInf(v, 0) || math.IsNaN(v) {
		return 0, false
	}
	return v * k, true
}

// tagAttr is the value of an attribute in the text of a start tag.
func tagAttr(tag, name string) string {
	const space = " \t\r\n\f"
	for i := strings.IndexAny(tag, space); i >= 0 && i < len(tag); {
		rest := strings.TrimLeft(tag[i:], space+"/")
		eq := strings.IndexByte(rest, '=')
		if eq < 0 {
			return ""
		}
		key := strings.TrimSpace(rest[:eq])
		if at := strings.LastIndexAny(key, space); at >= 0 {
			key = key[at+1:]
		}
		rest = strings.TrimLeft(rest[eq+1:], space)
		if rest == "" {
			return ""
		}
		var v string
		if q := rest[0]; q == '"' || q == '\'' {
			var ok bool
			if v, rest, ok = strings.Cut(rest[1:], string(q)); !ok {
				return ""
			}
		} else if end := strings.IndexAny(rest, space); end >= 0 {
			v, rest = rest[:end], rest[end:]
		} else {
			v, rest = rest, ""
		}
		if key == name {
			return v
		}
		i = len(tag) - len(rest)
	}
	return ""
}
