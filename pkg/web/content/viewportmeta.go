package content

import (
	"math"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
)

// How large a page is laid out on a telephone, and how much of it that shows:
// <meta name="viewport"> as Blink reads it (HTMLMetaElement::ParseViewportContentAttribute,
// ViewportDescription::Resolve and PageScaleConstraintsSet). Here only an emulated
// device has it.

// Lengths and scales that aren't numbers.
const (
	viewAuto   = -1
	viewWidth  = -2 // device-width
	viewHeight = -3 // device-height
	viewExtend = -4 // extend-to-zoom
)

// telephoneWidth is the least that a page gets that says nothing of a viewport.
const telephoneWidth = 980

type viewportMeta struct {
	said              bool // there is one
	minW, maxW        float64
	minH, maxH        float64
	zoom, least, most float64
	fixed             bool // user-scalable=no
}

func parseViewportMeta(content string) viewportMeta {
	m := viewportMeta{said: true, minW: viewAuto, maxW: viewAuto, minH: viewAuto, maxH: viewAuto, zoom: viewAuto, least: viewAuto, most: viewAuto}
	s := strings.ToLower(content)
	i := 0
	apart := func() bool { return i < len(s) && strings.IndexByte(" \t\n\r=,\x00", s[i]) >= 0 }
	word := func() string {
		from := i
		for i < len(s) && !apart() {
			i++
		}
		return s[from:i]
	}
	for i < len(s) {
		for apart() {
			i++
		}
		key := word()
		for i < len(s) && s[i] != '=' && s[i] != ',' {
			i++
		}
		for apart() && s[i] != ',' {
			i++
		}
		m.set(key, word())
	}
	if m.least == viewAuto {
		m.least = 0.25
	}
	if m.most == viewAuto {
		m.most, m.least = 5, min(m.least, 5)
	}
	return m
}

func (m *viewportMeta) set(key, value string) {
	number := func() (float64, bool) {
		n := 0
		if n < len(value) && (value[0] == '-' || value[0] == '+') {
			n++
		}
		return leadingFloat(value, n)
	}
	length := func() float64 {
		switch value {
		case "device-width":
			return viewWidth
		case "device-height":
			return viewHeight
		}
		if v, ok := number(); ok && v >= 0 {
			return min(10000, max(v, 1))
		}
		return viewAuto
	}
	scale := func() float64 {
		switch value {
		case "yes":
			return 1
		case "no":
			return 0
		case "device-width", "device-height":
			return 10
		}
		v, _ := number()
		if v < 0 {
			return viewAuto
		}
		return min(10, max(v, 0.1))
	}
	switch key {
	case "width":
		if v := length(); v != viewAuto {
			m.minW, m.maxW = viewExtend, v
		}
	case "height":
		if v := length(); v != viewAuto {
			m.minH, m.maxH = viewExtend, v
		}
	case "initial-scale":
		m.zoom = scale()
	case "minimum-scale":
		m.least = scale()
	case "maximum-scale":
		m.most = scale()
	case "user-scalable":
		switch value {
		case "yes", "device-width", "device-height":
			m.fixed = false
		case "no":
			m.fixed = true
		default:
			v, _ := number()
			m.fixed = math.Abs(v) < 1
		}
	}
}

// leadingFloat reads the number that s begins with; its sign is s[:n].
func leadingFloat(s string, n int) (float64, bool) {
	v, unit, digits := 0.0, 1.0, false
	i := n
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		v, digits = v*10+float64(s[i]-'0'), true
	}
	if i < len(s) && s[i] == '.' {
		for i++; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
			unit /= 10
			v, digits = v+float64(s[i]-'0')*unit, true
		}
	}
	if n > 0 && s[0] == '-' {
		v = -v
	}
	return v, digits
}

// either is fn of those of a and b that are known.
func either(a, b float64, fn func(a, b float64) float64) float64 {
	if a == viewAuto {
		return b
	} else if b == viewAuto {
		return a
	}
	return fn(a, b)
}

func smaller(a, b float64) float64 { return min(a, b) }
func larger(a, b float64) float64  { return max(a, b) }

// resolve is the size to lay the page out in on a screen of w by h, and the scales
// that the page wants: the first, which may be viewAuto, and the limits.
func (m viewportMeta) resolve(w, h float64) (width, height, zoom, low, high float64) {
	if !m.said {
		m = viewportMeta{minW: telephoneWidth, maxW: viewAuto, minH: viewAuto, maxH: viewAuto, zoom: viewAuto, least: 0.25, most: 5}
	} else if m.maxW == viewAuto {
		if m.zoom == viewAuto {
			m.minW, m.maxW = viewExtend, telephoneWidth
		} else if m.maxH == viewAuto {
			m.minW, m.maxW = viewExtend, viewExtend
		}
	}
	px := func(v float64) float64 {
		switch v {
		case viewWidth:
			return w
		case viewHeight:
			return h
		}
		return v
	}
	maxW, minW, maxH, minH := px(m.maxW), px(m.minW), px(m.maxH), px(m.minH)
	zoom, low, high = m.zoom, m.least, max(m.least, m.most)
	if zoom != viewAuto {
		zoom = max(low, min(high, zoom))
	}
	fit := func(minV, maxV, room float64) (float64, float64) {
		extend := either(zoom, high, smaller)
		if maxV == viewExtend {
			maxV = room / extend
		}
		if minV == viewExtend {
			minV = either(room/extend, maxV, larger)
		}
		return minV, maxV
	}
	minW, maxW = fit(minW, maxW, w)
	minH, maxH = fit(minH, maxH, h)
	width, height = viewAuto, viewAuto
	if minW != viewAuto || maxW != viewAuto {
		width = either(minW, either(maxW, w, smaller), larger)
	}
	if minH != viewAuto || maxH != viewAuto {
		height = either(minH, either(maxH, h, smaller), larger)
	}
	if width == viewAuto {
		if width = w; height != viewAuto && h > 0 {
			width = height * w / h
		}
	}
	if height == viewAuto {
		if height = h; w > 0 {
			height = width * h / w
		}
	}
	first := zoom
	if first == viewAuto {
		first = max(low, min(high, max(w/width, h/height)))
	}
	if m.fixed {
		low, high = first, first
	}
	return math.Floor(width), math.Floor(height), zoom, low, high
}

// viewportMeta is what the document says of its viewport.
func (p *Page) viewportMeta() (m viewportMeta) {
	if n := p.viewportNode(); n != nil {
		m = parseViewportMeta(n.Get("content"))
	}
	return m
}

// viewportNode is the element that says it, the last such one, or nil.
func (p *Page) viewportNode() (last *dom.Node) {
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		if n.Tag == "meta" && n.NS == "" && strings.EqualFold(n.Get("name"), "viewport") && n.HasAttr("content") {
			last = n
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	if p.Doc != nil {
		walk(p.Doc)
	}
	return last
}
