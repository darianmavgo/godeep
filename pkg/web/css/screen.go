package css

import (
	"math"
	"strconv"
	"strings"
	"sync/atomic"
)

// Screen is what a page is shown on, for its media queries. A Ratio of 0 is 1.
type Screen struct {
	W, H  float64 // of the window, in CSS pixels
	Ratio float64 // pixels of the screen for a CSS pixel
	Dark  bool
}

var activeRatio atomic.Uint64

// SetPixelRatio is SetViewport for the pixels of the screen in a CSS pixel.
func SetPixelRatio(r float64) {
	if r > 0 {
		activeRatio.Store(math.Float64bits(r))
	}
}

// PixelRatio is how many pixels of the screen make a CSS pixel.
func PixelRatio() float64 {
	if r := math.Float64frombits(activeRatio.Load()); r > 0 {
		return r
	}
	return 1
}

func activeScreen(dark bool) Screen {
	w, h := Viewport()
	return Screen{w, h, PixelRatio(), dark}
}

// ratioFeature evaluates the media features about pixels. unit is false for
// -webkit-device-pixel-ratio, which is a bare number.
func (s Screen) ratioFeature(name, val string) (on, known bool) {
	unit := true
	name, webkit := strings.CutPrefix(name, "-webkit-")
	side := ""
	for _, m := range []string{"min-", "max-"} {
		if rest, ok := strings.CutPrefix(name, m); ok {
			name, side = rest, m
		}
	}
	switch {
	case webkit && name == "device-pixel-ratio":
		unit = false
	case !webkit && name == "resolution":
	default:
		return false, false
	}
	want, ok := 0.0, false
	if unit {
		want, ok = resolution(val)
	} else if v, err := strconv.ParseFloat(val, 64); err == nil {
		want, ok = v, true
	} else if a, b, frac := strings.Cut(val, "/"); frac {
		x, err1 := strconv.ParseFloat(strings.TrimSpace(a), 64)
		y, err2 := strconv.ParseFloat(strings.TrimSpace(b), 64)
		want, ok = x/y, err1 == nil && err2 == nil && y > 0
	}
	if !ok {
		return false, true
	}
	const near = 1e-4 // 96dpi and 2.54cm are not exact
	switch side {
	case "min-":
		return s.Ratio >= want-near, true
	case "max-":
		return s.Ratio <= want+near, true
	}
	return math.Abs(s.Ratio-want) <= near, true
}

// resolution reads a number of pixels in a CSS pixel, such as 2x or 192dpi.
func resolution(s string) (float64, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, u := range []struct {
		name string
		of   float64
	}{{"dppx", 1}, {"dpcm", 96 / 2.54}, {"dpi", 96}, {"x", 1}} {
		if num, ok := strings.CutSuffix(s, u.name); ok {
			v, err := strconv.ParseFloat(num, 64)
			return v / u.of, err == nil && v >= 0
		}
	}
	return 0, false
}

// pictureTypes are the types that an image-set can offer.
var pictureTypes = map[string]bool{
	"image/png": true, "image/apng": true, "image/jpeg": true, "image/jpg": true, "image/gif": true, "image/webp": true,
	"image/avif": true, "image/jxl": true, "image/svg+xml": true, "image/bmp": true, "image/x-icon": true, "image/vnd.microsoft.icon": true,
}

// imageSet is the picture that v, an image-set(), has for a screen with ratio
// pixels in a CSS pixel, and how many of its own make one: the least that is
// enough, else the most there is. ok is false if v is something else.
func imageSet(v string, ratio float64) (picture string, density float64, ok bool) {
	v = strings.TrimSpace(v)
	low := strings.ToLower(v)
	rest, found := strings.CutPrefix(low, "-webkit-image-set(")
	if !found {
		rest, found = strings.CutPrefix(low, "image-set(")
	}
	if !found || !strings.HasSuffix(v, ")") {
		return "", 0, false
	}
	for _, part := range splitTopCommas(v[len(v)-len(rest) : len(v)-1]) {
		words := tokenize(part)
		if len(words) == 0 {
			continue
		}
		d, shown := 1.0, true
		for _, w := range words[1:] {
			if r, ok := resolution(w); ok {
				d = r
			} else if t, ok := strings.CutPrefix(strings.ToLower(w), "type("); ok {
				shown = pictureTypes[strings.Trim(t, `"') `)]
			}
		}
		if !shown || d <= 0 {
			continue
		}
		if density == 0 || density < ratio && d > density || d >= ratio && d < density {
			picture, density = words[0], d
		}
	}
	if q := picture; q != "" && (q[0] == '"' || q[0] == '\'') {
		picture = "url(" + q + ")"
	}
	return picture, density, true
}
