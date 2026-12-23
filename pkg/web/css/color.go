package css

import (
	"image/color"
	"math"
	"strconv"
	"strings"
)

// Named colors are the CSS Color 4 names copied from
// github.com/darianmavgo/godeep apps/gofar/engine/colors.go so computed
// colors match GoFar. System colors use that file's fixed light-theme values.

// namedColors are the CSS Color 4 named colors (0xRRGGBB).
var namedColors = map[string]uint32{
	"aliceblue": 0xf0f8ff, "antiquewhite": 0xfaebd7, "aqua": 0x00ffff, "aquamarine": 0x7fffd4, "azure": 0xf0ffff,
	"beige": 0xf5f5dc, "bisque": 0xffe4c4, "black": 0x000000, "blanchedalmond": 0xffebcd, "blue": 0x0000ff,
	"blueviolet": 0x8a2be2, "brown": 0xa52a2a, "burlywood": 0xdeb887, "cadetblue": 0x5f9ea0, "chartreuse": 0x7fff00,
	"chocolate": 0xd2691e, "coral": 0xff7f50, "cornflowerblue": 0x6495ed, "cornsilk": 0xfff8dc, "crimson": 0xdc143c,
	"cyan": 0x00ffff, "darkblue": 0x00008b, "darkcyan": 0x008b8b, "darkgoldenrod": 0xb8860b, "darkgray": 0xa9a9a9,
	"darkgreen": 0x006400, "darkgrey": 0xa9a9a9, "darkkhaki": 0xbdb76b, "darkmagenta": 0x8b008b, "darkolivegreen": 0x556b2f,
	"darkorange": 0xff8c00, "darkorchid": 0x9932cc, "darkred": 0x8b0000, "darksalmon": 0xe9967a, "darkseagreen": 0x8fbc8f,
	"darkslateblue": 0x483d8b, "darkslategray": 0x2f4f4f, "darkslategrey": 0x2f4f4f, "darkturquoise": 0x00ced1,
	"darkviolet": 0x9400d3, "deeppink": 0xff1493, "deepskyblue": 0x00bfff, "dimgray": 0x696969, "dimgrey": 0x696969,
	"dodgerblue": 0x1e90ff, "firebrick": 0xb22222, "floralwhite": 0xfffaf0, "forestgreen": 0x228b22, "fuchsia": 0xff00ff,
	"gainsboro": 0xdcdcdc, "ghostwhite": 0xf8f8ff, "gold": 0xffd700, "goldenrod": 0xdaa520, "gray": 0x808080,
	"green": 0x008000, "greenyellow": 0xadff2f, "grey": 0x808080, "honeydew": 0xf0fff0, "hotpink": 0xff69b4,
	"indianred": 0xcd5c5c, "indigo": 0x4b0082, "ivory": 0xfffff0, "khaki": 0xf0e68c, "lavender": 0xe6e6fa,
	"lavenderblush": 0xfff0f5, "lawngreen": 0x7cfc00, "lemonchiffon": 0xfffacd, "lightblue": 0xadd8e6,
	"lightcoral": 0xf08080, "lightcyan": 0xe0ffff, "lightgoldenrodyellow": 0xfafad2, "lightgray": 0xd3d3d3,
	"lightgreen": 0x90ee90, "lightgrey": 0xd3d3d3, "lightpink": 0xffb6c1, "lightsalmon": 0xffa07a,
	"lightseagreen": 0x20b2aa, "lightskyblue": 0x87cefa, "lightslategray": 0x778899, "lightslategrey": 0x778899,
	"lightsteelblue": 0xb0c4de, "lightyellow": 0xffffe0, "lime": 0x00ff00, "limegreen": 0x32cd32, "linen": 0xfaf0e6,
	"magenta": 0xff00ff, "maroon": 0x800000, "mediumaquamarine": 0x66cdaa, "mediumblue": 0x0000cd,
	"mediumorchid": 0xba55d3, "mediumpurple": 0x9370db, "mediumseagreen": 0x3cb371, "mediumslateblue": 0x7b68ee,
	"mediumspringgreen": 0x00fa9a, "mediumturquoise": 0x48d1cc, "mediumvioletred": 0xc71585, "midnightblue": 0x191970,
	"mintcream": 0xf5fffa, "mistyrose": 0xffe4e1, "moccasin": 0xffe4b5, "navajowhite": 0xffdead, "navy": 0x000080,
	"oldlace": 0xfdf5e6, "olive": 0x808000, "olivedrab": 0x6b8e23, "orange": 0xffa500, "orangered": 0xff4500,
	"orchid": 0xda70d6, "palegoldenrod": 0xeee8aa, "palegreen": 0x98fb98, "paleturquoise": 0xafeeee,
	"palevioletred": 0xdb7093, "papayawhip": 0xffefd5, "peachpuff": 0xffdab9, "peru": 0xcd853f, "pink": 0xffc0cb,
	"plum": 0xdda0dd, "powderblue": 0xb0e0e6, "purple": 0x800080, "rebeccapurple": 0x663399, "red": 0xff0000,
	"rosybrown": 0xbc8f8f, "royalblue": 0x4169e1, "saddlebrown": 0x8b4513, "salmon": 0xfa8072, "sandybrown": 0xf4a460,
	"seagreen": 0x2e8b57, "seashell": 0xfff5ee, "sienna": 0xa0522d, "silver": 0xc0c0c0, "skyblue": 0x87ceeb,
	"slateblue": 0x6a5acd, "slategray": 0x708090, "slategrey": 0x708090, "snow": 0xfffafa, "springgreen": 0x00ff7f,
	"steelblue": 0x4682b4, "tan": 0xd2b48c, "teal": 0x008080, "thistle": 0xd8bfd8, "tomato": 0xff6347,
	"turquoise": 0x40e0d0, "violet": 0xee82ee, "wheat": 0xf5deb3, "white": 0xffffff, "whitesmoke": 0xf5f5f5,
	"yellow": 0xffff00, "yellowgreen": 0x9acd32,
}

// systemColors are CSS2 system colors with GoFar's fixed light-theme values.
var systemColors = map[string]uint32{
	"activeborder": 0x000000, "activecaption": 0xffffff, "appworkspace": 0xffffff, "background": 0xffffff,
	"buttonface": 0xf0f0f0, "buttonhighlight": 0xf0f0f0, "buttonshadow": 0xf0f0f0, "buttontext": 0x000000,
	"captiontext": 0x000000, "graytext": 0x6d6d6d, "highlight": 0x0078d4, "highlighttext": 0xffffff,
	"inactiveborder": 0x000000, "inactivecaption": 0xffffff, "inactivecaptiontext": 0x808080,
	"infobackground": 0xffffff, "infotext": 0x000000, "menu": 0xffffff, "menutext": 0x000000,
	"scrollbar": 0xffffff, "threeddarkshadow": 0x000000, "threedface": 0xf0f0f0, "threedhighlight": 0x000000,
	"threedlightshadow": 0x000000, "threedshadow": 0x000000, "window": 0xffffff, "windowframe": 0x000000,
	"selecteditem": 0x1967d2, "selecteditemtext": 0xffffff, "accentcolor": 0x0075ff, "accentcolortext": 0xffffff,
	"windowtext": 0x000000, "canvas": 0xffffff, "canvastext": 0x000000, "linktext": 0x0000ee, "visitedtext": 0x551a8b,
	"buttonborder": 0x000000, "field": 0xffffff, "fieldtext": 0x000000, "mark": 0xffff00, "marktext": 0x000000,
}

// darkSystemColors are CSS Color 4 system colors when the used color-scheme is dark
// (matching Chromium/Blink dark-mode defaults).
var darkSystemColors = map[string]uint32{
	"canvas": 0x121212, "canvastext": 0xffffff,
	"window": 0x121212, "windowtext": 0xffffff,
	"field": 0x3b3b3b, "fieldtext": 0xffffff,
	"buttonface": 0x6b6b6b, "buttontext": 0xffffff, "buttonborder": 0xffffff, "threedface": 0x6b6b6b,
	"linktext": 0x9e9eff, "visitedtext": 0xd0adf0,
	"graytext": 0x808080, "highlight": 0x1967d2, "highlighttext": 0xffffff,
	"mark": 0xffff00, "marktext": 0x000000,
}

// isSchemeDependentColor reports whether s's resolved color depends on the
// element's used color-scheme (light-dark() or CSS system colors).
func isSchemeDependentColor(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	if strings.Contains(low, "light-dark(") {
		return true
	}
	_, ok := darkSystemColors[low]
	return ok
}

// ParseColor parses a CSS color in the default light color-scheme.
// current is true for the keyword currentcolor.
func ParseColor(s string) (c color.NRGBA, current bool, ok bool) {
	return ParseColorForScheme(s, false)
}

// ParseColorForScheme parses a CSS color with the element's used color-scheme
// (dark=true for dark scheme, false for light scheme). Supports CSS Color 5
// light-dark(<light>, <dark>) and dark-mode system colors.
func ParseColorForScheme(s string, dark bool) (c color.NRGBA, current bool, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return color.NRGBA{}, false, false
	}
	low := strings.ToLower(s)
	switch low {
	case "currentcolor":
		return color.NRGBA{}, true, true
	case "transparent":
		return color.NRGBA{0, 0, 0, 0}, false, true
	}
	if strings.HasPrefix(low, "light-dark(") && strings.HasSuffix(low, ")") {
		return parseLightDark(s, dark)
	}
	if strings.HasPrefix(s, "#") {
		c, ok = parseHex(s)
		return c, false, ok
	}
	if strings.HasPrefix(low, "rgb(") || strings.HasPrefix(low, "rgba(") {
		c, ok = parseRGB(s)
		return c, false, ok
	}
	if strings.HasPrefix(low, "hsl(") || strings.HasPrefix(low, "hsla(") {
		c, ok = parseHSL(s)
		return c, false, ok
	}
	if strings.HasPrefix(low, "oklch(") {
		c, ok = parseOKLCH(s)
		return c, false, ok
	}
	if rgb, found := namedColors[low]; found {
		return fromRGB(rgb), false, true
	}
	if dark {
		if rgb, found := darkSystemColors[low]; found {
			return fromRGB(rgb), false, true
		}
	}
	if rgb, found := systemColors[low]; found {
		return fromRGB(rgb), false, true
	}
	return color.NRGBA{}, false, false
}

// parseLightDark parses CSS Color 5 light-dark(<light-color>, <dark-color>).
// Both arguments must be valid colors per spec; returns the branch matching dark.
func parseLightDark(s string, dark bool) (color.NRGBA, bool, bool) {
	open := strings.IndexByte(s, '(')
	if open < 0 || !strings.HasSuffix(s, ")") {
		return color.NRGBA{}, false, false
	}
	inner := s[open+1 : len(s)-1]
	depth := 0
	comma := -1
	for i := 0; i < len(inner); i++ {
		switch inner[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				if comma >= 0 {
					return color.NRGBA{}, false, false // >2 arguments invalid
				}
				comma = i
			}
		}
	}
	if comma < 0 {
		return color.NRGBA{}, false, false
	}
	lightStr := strings.TrimSpace(inner[:comma])
	darkStr := strings.TrimSpace(inner[comma+1:])
	lc, lcur, lok := ParseColorForScheme(lightStr, false)
	dc, dcur, dok := ParseColorForScheme(darkStr, true)
	if !lok || !dok {
		return color.NRGBA{}, false, false
	}
	if dark {
		return dc, dcur, true
	}
	return lc, lcur, true
}

func fromRGB(rgb uint32) color.NRGBA {
	return color.NRGBA{R: uint8(rgb >> 16), G: uint8(rgb >> 8), B: uint8(rgb), A: 255}
}

func parseHex(s string) (color.NRGBA, bool) {
	h := s[1:]
	switch len(h) {
	case 3, 4:
		r := dupHex(h[0])
		g := dupHex(h[1])
		b := dupHex(h[2])
		a := 255
		if len(h) == 4 {
			a = dupHex(h[3])
		}
		if r < 0 || g < 0 || b < 0 || a < 0 {
			return color.NRGBA{}, false
		}
		return color.NRGBA{uint8(r), uint8(g), uint8(b), uint8(a)}, true
	case 6, 8:
		rv, err1 := strconv.ParseUint(h[0:2], 16, 8)
		gv, err2 := strconv.ParseUint(h[2:4], 16, 8)
		bv, err3 := strconv.ParseUint(h[4:6], 16, 8)
		if err1 != nil || err2 != nil || err3 != nil {
			return color.NRGBA{}, false
		}
		a := uint64(255)
		if len(h) == 8 {
			var err error
			a, err = strconv.ParseUint(h[6:8], 16, 8)
			if err != nil {
				return color.NRGBA{}, false
			}
		}
		return color.NRGBA{uint8(rv), uint8(gv), uint8(bv), uint8(a)}, true
	default:
		return color.NRGBA{}, false
	}
}

func dupHex(c byte) int {
	v := unhex(c)
	if v < 0 {
		return -1
	}
	return v<<4 | v
}

func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	default:
		return -1
	}
}

func parseRGB(s string) (color.NRGBA, bool) {
	open := strings.Index(s, "(")
	if open < 0 || !strings.HasSuffix(strings.TrimSpace(s), ")") {
		return color.NRGBA{}, false
	}
	body := s[open+1 : strings.LastIndex(s, ")")]
	body = strings.ReplaceAll(body, ",", " ")
	body = strings.ReplaceAll(body, "/", " ")
	f := strings.Fields(body)
	if len(f) < 3 {
		return color.NRGBA{}, false
	}
	r, ok1 := parseChan(f[0])
	g, ok2 := parseChan(f[1])
	b, ok3 := parseChan(f[2])
	if !(ok1 && ok2 && ok3) {
		return color.NRGBA{}, false
	}
	a := uint8(255)
	if len(f) >= 4 {
		av, ok := parseAlpha(f[3])
		if !ok {
			return color.NRGBA{}, false
		}
		a = av
	}
	return color.NRGBA{r, g, b, a}, true
}

func parseChan(s string) (uint8, bool) {
	if strings.HasSuffix(s, "%") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		if err != nil {
			return 0, false
		}
		return clamp8(v / 100 * 255), true
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return clamp8(v), true
}

func parseAlpha(s string) (uint8, bool) {
	if strings.HasSuffix(s, "%") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		if err != nil {
			return 0, false
		}
		return clamp8(v / 100 * 255), true
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	if v <= 1 {
		return clamp8(v * 255), true
	}
	return clamp8(v), true
}

func clamp8(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v + 0.5)
}

func parseHSL(s string) (color.NRGBA, bool) {
	open := strings.IndexByte(s, '(')
	close := strings.LastIndexByte(s, ')')
	if open < 0 || close <= open {
		return color.NRGBA{}, false
	}
	inner := strings.TrimSpace(s[open+1 : close])
	alpha := 1.0
	if slash := strings.IndexByte(inner, '/'); slash >= 0 {
		a, ok := parseAlphaVal(strings.TrimSpace(inner[slash+1:]))
		if !ok {
			return color.NRGBA{}, false
		}
		alpha = a
		inner = strings.TrimSpace(inner[:slash])
	}
	var parts []string
	if strings.ContainsRune(inner, ',') {
		parts = strings.Split(inner, ",")
	} else {
		parts = strings.Fields(inner)
	}
	if len(parts) < 3 || len(parts) > 4 {
		return color.NRGBA{}, false
	}
	h, ok := parseAngleDeg(parts[0])
	if !ok {
		return color.NRGBA{}, false
	}
	sat, ok := parsePct01(parts[1])
	if !ok {
		return color.NRGBA{}, false
	}
	lig, ok := parsePct01(parts[2])
	if !ok {
		return color.NRGBA{}, false
	}
	if len(parts) == 4 {
		a, ok := parseAlphaVal(parts[3])
		if !ok {
			return color.NRGBA{}, false
		}
		alpha = a
	}
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	c := (1 - math.Abs(2*lig-1)) * sat
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := lig - c/2
	var r1, g1, b1 float64
	switch {
	case h < 60:
		r1, g1, b1 = c, x, 0
	case h < 120:
		r1, g1, b1 = x, c, 0
	case h < 180:
		r1, g1, b1 = 0, c, x
	case h < 240:
		r1, g1, b1 = 0, x, c
	case h < 300:
		r1, g1, b1 = x, 0, c
	default:
		r1, g1, b1 = c, 0, x
	}
	return color.NRGBA{
		R: clampByte((r1 + m) * 255),
		G: clampByte((g1 + m) * 255),
		B: clampByte((b1 + m) * 255),
		A: clampByte(alpha * 255),
	}, true
}

func parseOKLCH(s string) (color.NRGBA, bool) {
	open := strings.IndexByte(s, '(')
	close := strings.LastIndexByte(s, ')')
	if open < 0 || close <= open {
		return color.NRGBA{}, false
	}
	inner := strings.TrimSpace(s[open+1 : close])
	alpha := 1.0
	if slash := strings.IndexByte(inner, '/'); slash >= 0 {
		a, ok := parseAlphaVal(strings.TrimSpace(inner[slash+1:]))
		if !ok {
			return color.NRGBA{}, false
		}
		alpha = a
		inner = strings.TrimSpace(inner[:slash])
	}
	parts := strings.Fields(inner)
	if len(parts) != 3 {
		return color.NRGBA{}, false
	}
	lVal, ok := parsePctOrNum(parts[0], 1.0)
	if !ok {
		return color.NRGBA{}, false
	}
	cVal, ok := parsePctOrNum(parts[1], 0.4)
	if !ok {
		return color.NRGBA{}, false
	}
	hDeg, ok := parseAngleDeg(parts[2])
	if !ok {
		return color.NRGBA{}, false
	}
	hRad := hDeg * math.Pi / 180.0
	a := cVal * math.Cos(hRad)
	b := cVal * math.Sin(hRad)

	l_ := lVal + 0.3963377774*a + 0.2158037573*b
	m_ := lVal - 0.1055613458*a - 0.0638541728*b
	s_ := lVal - 0.0894841775*a - 1.2914855480*b

	l3 := l_ * l_ * l_
	m3 := m_ * m_ * m_
	s3 := s_ * s_ * s_

	lr := +4.0767416621*l3 - 3.3077115913*m3 + 0.2309699292*s3
	lg := -1.2684380046*l3 + 2.6097574011*m3 - 0.3413193965*s3
	lb := -0.0041960863*l3 - 0.7034186147*m3 + 1.7076147010*s3

	return color.NRGBA{
		R: clampByte(linearToSRGB(lr) * 255),
		G: clampByte(linearToSRGB(lg) * 255),
		B: clampByte(linearToSRGB(lb) * 255),
		A: clampByte(alpha * 255),
	}, true
}

func linearToSRGB(x float64) float64 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	if x <= 0.0031308 {
		return 12.92 * x
	}
	return 1.055*math.Pow(x, 1.0/2.4) - 0.055
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

func parseAngleDeg(raw string) (float64, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.HasSuffix(s, "deg"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "deg"), 64)
		return v, err == nil
	case strings.HasSuffix(s, "rad"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "rad"), 64)
		return v * 180.0 / math.Pi, err == nil
	case strings.HasSuffix(s, "turn"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "turn"), 64)
		return v * 360.0, err == nil
	default:
		v, err := strconv.ParseFloat(s, 64)
		return v, err == nil
	}
}

func parsePct01(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if !strings.HasSuffix(s, "%") {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
	return v / 100.0, err == nil
}

func parsePctOrNum(raw string, pctScale float64) (float64, bool) {
	s := strings.TrimSpace(raw)
	if strings.HasSuffix(s, "%") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		return (v / 100.0) * pctScale, err == nil
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

func parseAlphaVal(raw string) (float64, bool) {
	return parsePctOrNum(raw, 1.0)
}
