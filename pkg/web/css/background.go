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
	f := tokenize(v)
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
		for _, name := range wideShorthands["background"] {
			emit(name, bgWhole+val, imp, order, out)
		}
		return
	}
	p := splitBackground(val)
	emit("background-color", p.color, imp, order, out)
	emit("background-image", p.image, imp, order, out)
	if usual := splitLayer(""); p.image != "none" || p.size != usual.size || p.repeat != usual.repeat || p.x != usual.x || p.y != usual.y || p.attached != usual.attached {
		for i, v := range p.all() {
			if i > 0 {
				emit(bgProps[i], v, imp, order, out)
			}
		}
	} else if p.clip != "border-box" {
		emit("background-clip", p.clip, imp, order, out)
	}
}

// expandMask emits the longhands of the mask shorthand.
func expandMask(val string, imp bool, order *int, out *[]Decl) {
	if strings.Contains(val, "var(") {
		for _, name := range maskProps {
			emit(name, bgWhole+val, imp, order, out)
		}
		return
	}
	p := splitBackground(val)
	all := p.all()
	for i, name := range maskProps {
		emit(name, all[i], imp, order, out)
	}
}

// bgWhole marks the value of a longhand that is all of a background shorthand.
const bgWhole = "\x00"

type bgParts struct{ color, image, size, repeat, x, y, origin, clip, attached string }

func (p *bgParts) all() [8]string {
	return [8]string{p.image, p.size, p.repeat, p.x, p.y, p.origin, p.clip, p.attached}
}

// bgPart is the part of a shorthand with its variables filled in that prop has.
func bgPart(id propID, val string) string {
	val, whole := strings.CutPrefix(val, bgWhole)
	if !whole {
		return val
	}
	p := splitBackground(val)
	if id == propBackgroundColor {
		return p.color
	}
	for i, v := range p.all() {
		if id == bgIDs[i] || i < len(maskIDs) && id == maskIDs[i] {
			return v
		}
	}
	return val
}

// splitBackground takes apart a background or mask shorthand. The color is in
// the last layer.
func splitBackground(val string) bgParts {
	layers := splitTopCommas(val)
	p := bgParts{color: "transparent"}
	if len(layers) == 0 {
		return p
	}
	for _, tok := range tokenize(layers[len(layers)-1]) {
		if _, _, ok := ParseColor(tok); ok || strings.EqualFold(tok, "currentcolor") || strings.HasPrefix(strings.ToLower(tok), "light-dark(") {
			p.color = tok
		}
	}
	var all [8][]string
	for _, l := range layers {
		one := splitLayer(l)
		for i, v := range one.all() {
			all[i] = append(all[i], v)
		}
	}
	for i, to := range [8]*string{&p.image, &p.size, &p.repeat, &p.x, &p.y, &p.origin, &p.clip, &p.attached} {
		*to = strings.Join(all[i], ", ")
	}
	return p
}

func splitLayer(val string) bgParts {
	p := bgParts{image: "none", size: "auto", repeat: "repeat", x: "0%", y: "0%", origin: "auto", clip: "border-box", attached: "scroll"}
	var pos, size, repeat, box []string
	sizing := false
	for _, tok := range bgTokens(val) {
		low := strings.ToLower(tok)
		switch {
		case low == "/":
			sizing = true
			continue
		case strings.Contains(low, "url(") || strings.Contains(low, "gradient(") || strings.Contains(low, "image-set("):
			p.image = tok
		case strings.HasPrefix(low, "repeat") || low == "no-repeat" || low == "space" || low == "round":
			repeat = append(repeat, low)
		case low == "cover" || low == "contain":
			size = append(size, low)
		case low == "left" || low == "right" || low == "top" || low == "bottom" || low == "center":
			pos = append(pos, low)
		case low == "fixed" || low == "local" || low == "scroll":
			p.attached = low
		case bgBox(low) != "":
			box = append(box, low)
		default:
			if _, ok := parseLen(low); !ok {
				break // a color
			}
			if sizing && len(size) < 2 {
				size = append(size, low)
				continue
			}
			pos = append(pos, low)
		}
		sizing = sizing && len(size) > 0 && len(size) < 2
	}
	if len(size) > 0 {
		p.size = strings.Join(size, " ")
	}
	if len(repeat) > 0 {
		p.repeat = strings.Join(repeat, " ")
	}
	if len(box) > 0 {
		p.origin, p.clip = box[0], box[len(box)-1]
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

// bgTokens is tokenize with every slash that isn't in a function a token of its own.
func bgTokens(v string) (out []string) {
	for _, tok := range tokenize(v) {
		depth, from, quote := 0, 0, byte(0)
		for i := range len(tok) {
			switch c := tok[i]; {
			case quote != 0:
				if c == quote {
					quote = 0
				}
			case c == '"' || c == '\'':
				quote = c
			case c == '(':
				depth++
			case c == ')':
				if depth--; depth == 0 { // what comes right after isn't of the function
					out = append(out, tok[from:i+1])
					from = i + 1
				}
			case c == '/' && depth == 0:
				if i > from {
					out = append(out, tok[from:i])
				}
				out = append(out, "/")
				from = i + 1
			}
		}
		if from < len(tok) {
			out = append(out, tok[from:])
		}
	}
	return out
}

// FitObject is where a picture of iw by ih stands in the w by h room it has,
// from the corner of that, as object-fit and object-position have it.
func (st *Style) FitObject(w, h, iw, ih float64) (x, y, dw, dh float64) {
	dw, dh = w, h
	if st == nil || iw <= 0 || ih <= 0 || w <= 0 || h <= 0 {
		return 0, 0, dw, dh
	}
	k := min(w/iw, h/ih)
	switch st.ObjectFit {
	case "cover":
		k = max(w/iw, h/ih)
	case "contain":
	case "none":
		k = 1
	case "scale-down":
		k = min(k, 1)
	default:
		return 0, 0, dw, dh
	}
	dw, dh = iw*k, ih*k
	if st.ObjectPosition == "" {
		return (w - dw) / 2, (h - dh) / 2, dw, dh
	}
	px, py := bgPosition(st.ObjectPosition)
	spot := func(s bgSpot, room float64) float64 {
		at, _ := Resolve(s.at, st.FontSize, 0) // room is less than 0 for a picture that is cut
		if all, ok := Resolve(s.at, st.FontSize, 1000); ok {
			at += (all - at) / 1000 * room
		}
		if s.end {
			return room - at
		}
		return at
	}
	return spot(px, w-dw), spot(py, h-dh), dw, dh
}
