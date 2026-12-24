package css

import "strings"

// BGPlace is the size, place and repetition of a background picture. Its zero
// value is the initial one: the picture's own size, from the top left corner,
// repeated both ways.
type BGPlace struct {
	Fit         string // cover, contain, or "" for W and H
	W, H        Length
	X, Y        Length // from the left and top; auto is 0
	Right       bool   // X is from the right
	Bottom      bool   // Y is from the bottom
	OnceX, Once bool   // it isn't repeated along, or down
}

// Sized reports whether the picture is given a size.
func (b BGPlace) Sized() bool { return b.Fit != "" || b.W.Unit != UnitAuto || b.H.Unit != UnitAuto }

// layer is the part of a comma-separated list for background layer i.
func layer(v string, i int) string {
	if !strings.Contains(v, ",") {
		return v
	}
	parts := splitTopCommas(v)
	if len(parts) == 0 {
		return ""
	}
	return parts[i%len(parts)]
}

// imageLayer is the layer of a background-image that is painted: the one with
// a picture's address, or the first.
func imageLayer(v string) int {
	for i, part := range splitTopCommas(v) {
		if strings.Contains(strings.ToLower(part), "url(") {
			return i
		}
	}
	return 0
}

func (b *BGPlace) setSize(v string) {
	b.Fit, b.W, b.H = "", Length{}, Length{}
	f := tokenize(strings.ToLower(v))
	if len(f) == 0 {
		return
	}
	if f[0] == "cover" || f[0] == "contain" {
		b.Fit = f[0]
		return
	}
	b.W, _ = parseLen(f[0])
	if len(f) > 1 {
		b.H, _ = parseLen(f[1])
	}
}

func (b *BGPlace) setRepeat(v string) {
	b.OnceX, b.Once = false, false
	f := strings.Fields(strings.ToLower(v))
	switch {
	case len(f) == 0:
	case f[0] == "repeat-x":
		b.Once = true
	case f[0] == "repeat-y":
		b.OnceX = true
	default:
		b.OnceX = f[0] == "no-repeat"
		b.Once = f[len(f)-1] == "no-repeat"
	}
}

// bgSpot is a place along one axis.
type bgSpot struct {
	at  Length
	end bool
}

// bgPosition parses a background-position. A value for only one axis, as in
// background-position-x, is good for that axis.
func bgPosition(v string) (x, y bgSpot) {
	half := bgSpot{at: Length{Unit: UnitPercent, Value: 50}}
	var spots [2]bgSpot
	var set [2]bool
	f := tokenize(strings.ToLower(v))
	offset := func(i int) (Length, bool) { // after a side, in the forms of three and four values
		if len(f) > 2 && i+1 < len(f) {
			return parseLen(f[i+1])
		}
		return Length{}, false
	}
	put := func(axis int, s bgSpot) {
		if set[axis] {
			axis = 1 - axis
		}
		spots[axis], set[axis] = s, true
	}
	var centers int
	for i := 0; i < len(f); i++ {
		switch f[i] {
		case "left", "right", "top", "bottom":
			s := bgSpot{end: f[i] == "right" || f[i] == "bottom"}
			axis := 0
			if f[i] == "top" || f[i] == "bottom" {
				axis = 1
			}
			l, ok := offset(i)
			if ok {
				i++
			}
			s.at = l
			put(axis, s)
		case "center":
			centers++
		default:
			if l, ok := parseLen(f[i]); ok {
				axis := 0
				if i > 0 {
					axis = 1
				}
				put(axis, bgSpot{at: l})
			}
		}
	}
	if centers > 0 || len(f) == 1 { // the other axis of one value is in the middle
		for axis := range spots {
			if !set[axis] {
				spots[axis] = half
			}
		}
	}
	return spots[0], spots[1]
}

func (b *BGPlace) setX(v string) {
	x, _ := bgPosition(v)
	b.X, b.Right = x.at, x.end
}

func (b *BGPlace) setY(v string) {
	f := strings.Fields(v)
	x, y := bgPosition(v)
	if l, ok := parseLen(v); ok && len(f) == 1 {
		x.at, y = l, bgSpot{at: l}
	}
	b.Y, b.Bottom = y.at, y.end
}

// expandBackground emits the longhands of the background shorthand.
func expandBackground(val string, imp bool, order *int, out *[]Decl) {
	if strings.Contains(val, "var(") {
		// What it holds is known when the variables are; each longhand
		// then takes its part of the whole.
		for _, name := range []string{"background-color", "background-image", "background-size", "background-repeat", "background-position-x", "background-position-y"} {
			emit(name, bgWhole+val, imp, order, out)
		}
		return
	}
	p := splitBackground(val)
	emit("background-color", p.color, imp, order, out)
	emit("background-image", p.image, imp, order, out)
	if p.image != "none" {
		emit("background-size", p.size, imp, order, out)
		emit("background-repeat", p.repeat, imp, order, out)
		emit("background-position-x", p.x, imp, order, out)
		emit("background-position-y", p.y, imp, order, out)
	}
}

var maskProps = []string{"mask-image", "mask-size", "mask-repeat", "mask-position-x", "mask-position-y"}

// expandMask emits the longhands of the mask shorthand.
func expandMask(val string, imp bool, order *int, out *[]Decl) {
	if strings.Contains(val, "var(") {
		for _, name := range maskProps {
			emit(name, bgWhole+val, imp, order, out)
		}
		return
	}
	p := splitBackground(val)
	for i, v := range []string{p.image, p.size, p.repeat, p.x, p.y} {
		emit(maskProps[i], v, imp, order, out)
	}
}

// bgWhole marks the value of a longhand that is all of a background shorthand.
const bgWhole = "\x00"

type bgParts struct{ color, image, size, repeat, x, y string }

// bgPart is the part of a shorthand with its variables filled in that prop has.
func bgPart(id propID, val string) string {
	val, whole := strings.CutPrefix(val, bgWhole)
	if !whole {
		return val
	}
	p := splitBackground(val)
	switch id {
	case propBackgroundColor:
		return p.color
	case propBackgroundImage, propMaskImage:
		return p.image
	case propBGSize, propMaskSize:
		return p.size
	case propBGRepeat, propMaskRepeat:
		return p.repeat
	case propBGX, propMaskX:
		return p.x
	case propBGY, propMaskY:
		return p.y
	}
	return val
}

// splitBackground takes apart the painted layer of a background shorthand,
// and its color, which is in the last layer.
func splitBackground(val string) bgParts {
	p := bgParts{color: "transparent", image: "none", size: "auto", repeat: "repeat", x: "0", y: "0"}
	layers := splitTopCommas(val)
	if len(layers) == 0 {
		return p
	}
	for _, tok := range tokenize(layers[len(layers)-1]) {
		if _, _, ok := ParseColor(tok); ok || strings.EqualFold(tok, "currentcolor") || strings.HasPrefix(strings.ToLower(tok), "light-dark(") {
			p.color = tok
		}
	}
	at := imageLayer(val)
	var pos, size, repeat []string
	sizing := false
	for _, tok := range bgTokens(layers[at]) {
		low := strings.ToLower(tok)
		switch {
		case low == "/":
			sizing = true
			continue
		case strings.Contains(low, "url(") || strings.Contains(low, "gradient("):
			p.image = tok
		case strings.HasPrefix(low, "repeat") || low == "no-repeat" || low == "space" || low == "round":
			repeat = append(repeat, low)
		case low == "cover" || low == "contain":
			size = append(size, low)
		case low == "left" || low == "right" || low == "top" || low == "bottom" || low == "center":
			pos = append(pos, low)
		default:
			if _, ok := parseLen(low); !ok {
				break // a color, attachment or box
			}
			if sizing && len(size) < 2 {
				size = append(size, low)
				continue
			}
			pos = append(pos, low)
		}
		sizing = sizing && len(size) > 0 && len(size) < 2
	}
	if p.image != "none" && len(layers) > 1 && !strings.Contains(strings.ToLower(p.image), "url(") {
		p.image = strings.Join(layers, ",") // what the gradient's parser makes of it
	}
	if len(size) > 0 {
		p.size = strings.Join(size, " ")
	}
	if len(repeat) > 0 {
		p.repeat = strings.Join(repeat, " ")
	}
	if len(pos) > 0 {
		p.x = strings.Join(pos, " ")
		p.y = p.x
		if _, ok := parseLen(p.x); ok {
			p.y = "50%" // one length is for the other axis
		}
	}
	return p
}

// bgTokens is tokenize with every slash a token of its own.
func bgTokens(v string) (out []string) {
	for _, tok := range tokenize(v) {
		if strings.Contains(tok, "(") && !strings.HasPrefix(tok, "/") {
			// A slash in a function is its own; what comes right after
			// the function isn't.
			if i := strings.LastIndexByte(tok, ')'); i >= 0 && i+1 < len(tok) {
				out = append(out, tok[:i+1])
				tok = tok[i+1:]
			} else {
				out = append(out, tok)
				continue
			}
		}
		for {
			i := strings.IndexByte(tok, '/')
			if i < 0 {
				break
			}
			if i > 0 {
				out = append(out, tok[:i])
			}
			out = append(out, "/")
			tok = tok[i+1:]
		}
		if tok != "" {
			out = append(out, tok)
		}
	}
	return out
}
