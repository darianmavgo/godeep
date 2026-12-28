package css

import (
	"image/color"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// shade is a color as Blink keeps it: the numbers of the space that it was
// written in, of which some may be missing ("none").
type shade struct {
	sp   *space
	v    [3]float64
	a    float64
	none [4]bool // the last is that of a
}

// old reports whether s is one of the colors that are written as rgb() or
// rgba(), whatever they were written as.
func (s shade) old() bool {
	return (s.sp == rgb255 || s.sp == hslSpace || s.sp == hwbSpace) && s.none == [4]bool{}
}

func shadeOf(c color.NRGBA) shade {
	return shade{sp: rgb255, v: [3]float64{float64(c.R), float64(c.G), float64(c.B)}, a: float64(c.A) / 255}
}

// newShade holds the numbers to what they can be.
func newShade(sp *space, v [3]float64, a float64, none [4]bool) shade {
	for i := range v {
		if none[i] {
			v[i] = 0
		}
	}
	if none[3] {
		a = 0
	}
	switch sp {
	case labSpace, lchSpace, oklabSpace, oklchSpace:
		v[0] = min(max(v[0], 0), sp.full[0])
	}
	if sp == lchSpace || sp == oklchSpace {
		v[1] = max(v[1], 0)
	}
	return shade{sp, v, min(max(a, 0), 1), none}
}

// in is s in another space. What is missing counts as 0, except for a gray's
// hue, which goes missing.
func (s shade) in(sp *space) shade {
	if s.sp == sp {
		return s
	}
	out := shade{sp: sp, a: s.a, none: [4]bool{3: s.none[3]}}
	switch {
	case s.sp.flat == sp: // from round to flat without going through sRGB
		sin, cos := math.Sincos(s.v[2] * math.Pi / 180)
		out.v = [3]float64{s.v[0], s.v[1] * cos, s.v[1] * sin}
	case sp.flat == s.sp && sp.flat != nil:
		out.v = [3]float64{s.v[0], math.Hypot(s.v[1], s.v[2]), turn(math.Atan2(s.v[2], s.v[1]) * 180 / math.Pi)}
	default:
		out.v = sp.from(s.sp.to(s.v))
	}
	switch sp {
	case lchSpace:
		out.none[2] = out.v[1] <= 0.02
	case oklchSpace:
		out.none[2] = out.v[1] <= 0.00005
	case hslSpace:
		out.none[0] = out.v[1] < 1e-5
	case hwbSpace:
		out.none[0] = out.v[1]+out.v[2] >= 100-1e-5
	}
	return out
}

// kin is what kind of space sp is: those of one kind have the same numbers.
func (sp *space) kin() byte {
	switch sp {
	case labSpace, oklabSpace:
		return 'a'
	case lchSpace, oklchSpace:
		return 'c'
	case hslSpace:
		return 'h'
	case hwbSpace:
		return 'w'
	}
	return 'r'
}

// toMix is s in another space, where what is missing stays missing if the
// spaces have a number for the same thing.
func (s shade) toMix(sp *space) shade {
	if s.sp == sp {
		return s
	}
	out, n := s.in(sp), s.none
	var gone [3]bool
	from, to := s.sp.kin(), sp.kin()
	switch {
	case from == to || n[0] && n[1] && n[2]:
		gone = [3]bool(n[:3])
	case from == 'a' && to == 'c', from == 'c' && to == 'a':
		gone = [3]bool{n[0], n[1] && n[2], n[1] && n[2]}
	case from == 'a' && to == 'h':
		gone = [3]bool{n[1] && n[2], n[1] && n[2], n[0]}
	case from == 'c' && to == 'h', from == 'h' && to == 'c':
		gone = [3]bool{n[2], n[1], n[0]}
	case from == 'c' && to == 'w':
		gone = [3]bool{n[2], n[0] && n[1], n[0] && n[1]}
	case from == 'h' && to == 'a':
		gone = [3]bool{n[2], n[0] && n[1], n[0] && n[1]}
	case from == 'h' && to == 'w', from == 'w' && to == 'h':
		gone = [3]bool{n[0], n[1] && n[2], n[1] && n[2]}
	case from == 'w' && to == 'c':
		gone = [3]bool{n[1] && n[2], n[1] && n[2], n[0]}
	}
	for i, g := range gone {
		if g {
			out.v[i], out.none[i] = 0, true
		}
	}
	return out
}

// mix is the color p of the way from a to b. way is how the hues go around.
func (sp *space) mix(way string, a, b shade, p float64) shade {
	a, b = a.toMix(sp), b.toMix(sp)
	for i := range a.none { // what one of them lacks it has from the other
		if a.none[i] == b.none[i] {
			continue
		}
		from, to := &b, &a
		if b.none[i] {
			from, to = to, from
		}
		if to.none[i] = false; i == 3 {
			to.a = from.a
		} else {
			to.v[i] = from.v[i]
		}
	}
	none := a.none
	if none[3] {
		a.a, b.a = 1, 1
	}
	all := a.a*(1-p) + b.a*p
	var v [3]float64
	for i := range v {
		x, y := a.v[i], b.v[i]
		if i == sp.hue {
			switch d := y - x; {
			case way == "increasing" && d < 0:
				y += 360
			case way == "decreasing" && d > 0:
				x += 360
			case way == "longer" && d > 0 && d < 180, (way == "" || way == "shorter") && d > 180:
				x += 360
			case way == "longer" && d > -180 && d <= 0, (way == "" || way == "shorter") && d < -180:
				y += 360
			}
			v[i] = turn(x*(1-p) + y*p)
			continue
		}
		if v[i] = x*a.a*(1-p) + y*b.a*p; all != 0 {
			v[i] /= all
		}
	}
	return newShade(sp, v, all, none)
}

func (s shade) color() color.NRGBA {
	if s.sp == rgb255 {
		const half = 1e-6
		return color.NRGBA{R: clampByte(s.v[0] + half), G: clampByte(s.v[1] + half), B: clampByte(s.v[2] + half), A: clampByte(s.a*255 + half)}
	}
	return tint{s.sp.to(s.v), s.a}.color()
}

// text is s as scripts read it.
func (s shade) text() string {
	if s.old() {
		return cssColor(s.color())
	}
	sp := s.sp
	if sp == rgb255 {
		s.v, sp = each(s.v, func(x float64) float64 { return x / 255 }), rgbSpaces["srgb"]
	}
	var b strings.Builder
	name := shadeSpace(sp)
	if colorFuncs[name] == nil {
		b.WriteString("color(" + name + " ")
	} else {
		b.WriteString(name + "(")
	}
	for i, v := range s.v {
		if i > 0 {
			b.WriteByte(' ')
		}
		unit := ""
		if i > 0 && (sp == hslSpace || sp == hwbSpace) {
			unit = "%"
		}
		switch {
		case s.none[i]:
			b.WriteString("none")
		case math.IsInf(v, 0):
			b.WriteString("calc(" + strings.Replace(strconv.FormatFloat(v, 'g', -1, 64), "Inf", "infinity", 1))
			if unit != "" {
				b.WriteString(" * 1%")
			}
			b.WriteByte(')')
		default:
			b.WriteString(colorDigits(v) + unit)
		}
	}
	switch {
	case s.none[3]:
		b.WriteString(" / none")
	case float32(s.a) != 1:
		b.WriteString(" / " + colorDigits(s.a))
	}
	b.WriteByte(')')
	return strings.Replace(b.String(), "+infinity", "infinity", 1)
}

// colorDigits is a number with six digits, as Blink writes its floats.
func colorDigits(v float64) string {
	if math.Abs(v) < 1e-9 {
		return "0"
	}
	s := strconv.FormatFloat(float64(float32(v)), 'g', 6, 64)
	if m, e, ok := strings.Cut(s, "e"); ok { // 1e-07
		if few, err := strconv.ParseFloat(s, 64); err == nil && math.Abs(few) < 1 && math.Abs(few) >= 1e-6 {
			return strconv.FormatFloat(few, 'f', -1, 64)
		}
		if n, err := strconv.Atoi(e); err == nil {
			s = m + "e" + map[bool]string{true: "+"}[n > 0] + strconv.Itoa(n)
		}
	}
	return s
}

func shadeSpace(sp *space) string {
	switch sp {
	case rgb255:
		return "rgb"
	case hslSpace:
		return "hsl"
	case rgbSpaces["xyz-d65"]:
		return "xyz-d65"
	}
	for name, one := range colorFuncs {
		if one == sp {
			return name
		}
	}
	for name, one := range rgbSpaces {
		if one == sp {
			return name
		}
	}
	return ""
}

// channel is one of the numbers of a color that is being read.
type channel struct {
	kind  byte    // n, % or the 0 of none; k for one of the origin's, c for a calculation
	v     float64 // of n and %
	s     string  // as it was written, in small letters
	of    byte    // what kind of number a calculation gives, n or %
	fixed bool    // it gives the same everywhere
}

// colorTree is a color that has been read.
type colorTree struct {
	kind   byte // s for a shade, w for a word, u for numbers that depend on the element, and r, m, a, c, l for from, color-mix, alpha, contrast-color, light-dark
	shade  shade
	word   string
	sp     *space
	ch     []channel
	alpha  *channel
	parts  []*colorTree
	shares []*channel
	way    string
}

func readColor(s string) *colorTree {
	if strings.Contains(s, "/*") {
		var b strings.Builder
		for {
			before, rest, ok := strings.Cut(s, "/*")
			if b.WriteString(before); !ok {
				break
			}
			_, s, _ = strings.Cut(rest, "*/")
		}
		s = b.String()
	}
	if s = strings.TrimSpace(s); strings.IndexFunc(s, func(r rune) bool { return r > 127 }) >= 0 {
		return nil // also the sign for kelvins, which would become a k
	}
	s = strings.ToLower(s)
	name, rest, call := strings.Cut(s, "(")
	if !call {
		if c, current, ok := parsePlainColor(s, false, color.NRGBA{}); !ok {
			return nil
		} else if current || s == "transparent" || nameByte(s[0]) {
			return &colorTree{kind: 'w', word: s}
		} else {
			return &colorTree{kind: 's', shade: shadeOf(c)}
		}
	}
	if closeParen(s, len(name)) != len(s)-1 {
		return nil
	}
	rest = strings.TrimSpace(rest[:len(rest)-1])
	switch name {
	case "light-dark":
		p := splitTopCommas(rest)
		if len(p) != 2 {
			return nil
		}
		t := &colorTree{kind: 'l', parts: []*colorTree{readColor(p[0]), readColor(p[1])}}
		if t.parts[0] == nil || t.parts[1] == nil {
			return nil
		}
		return t
	case "contrast-color":
		if of := readColor(rest); of != nil {
			return &colorTree{kind: 'c', parts: []*colorTree{of}}
		}
		return nil
	case "color-mix":
		return readMix(rest)
	}
	return readNumbers(name, rest)
}

// readNumbers reads the functions with three numbers, and alpha().
func readNumbers(name, rest string) *colorTree {
	sp := colorFuncs[name]
	if sp == nil && name != "color" && name != "alpha" {
		return nil
	}
	t := &colorTree{kind: 'u', sp: sp}
	parts := splitTopCommas(rest)
	comma := len(parts) > 1
	var words []string
	slash := ""
	if comma { // as it was once written
		if sp != rgb255 && sp != hslSpace || len(parts) != 3 && len(parts) != 4 {
			return nil
		}
		if words = parts[:3]; len(parts) == 4 {
			if slash = parts[3]; slash == "" {
				return nil
			}
		}
	} else {
		halves := splitTop(rest, '/')
		if len(halves) > 2 {
			return nil
		}
		if words = tokenize(apart(halves[0])); len(halves) == 2 {
			if slash = strings.TrimSpace(halves[1]); slash == "" {
				return nil
			}
		}
		if len(words) > 1 && words[0] == "from" {
			of := readColor(words[1])
			if of == nil {
				return nil
			}
			t.kind, t.parts, words = 'r', []*colorTree{of}, words[2:]
		}
	}
	if name == "alpha" {
		if t.kind != 'r' || len(words) != 0 || slash == "" {
			return nil
		}
		t.kind = 'a'
	} else {
		if name == "color" {
			if len(words) == 0 {
				return nil
			}
			if t.sp = rgbSpaces[words[0]]; t.sp == nil {
				return nil
			}
			words = words[1:]
		}
		if len(words) != 3 {
			return nil
		}
	}
	names := ""
	if t.kind == 'r' {
		names = t.sp.names + " alpha"
	} else if t.kind == 'a' {
		names = "alpha"
	}
	percents := 0
	for i, w := range words {
		c, ok := readChannel(w, i == t.sp.hue, names)
		if !ok || comma && (c.kind == '0' || t.sp == hslSpace && i > 0 && c.of != '%') {
			return nil
		}
		if c.of == '%' {
			percents++
		}
		t.ch = append(t.ch, c)
	}
	if comma && t.sp == rgb255 && percents != 0 && percents != 3 {
		return nil
	}
	if slash != "" {
		c, ok := readChannel(slash, false, names)
		if !ok || comma && c.kind == '0' {
			return nil
		}
		t.alpha = &c
	}
	if t.kind != 'u' {
		return t
	}
	plain := t.sp == rgb255 || t.sp == hslSpace || t.sp == hwbSpace // where calc() goes once it is worked out
	for _, c := range append(t.ch, channel{kind: 'n'}) {
		if c.kind == 'c' && !(plain && c.fixed) {
			return t
		}
	}
	if t.alpha != nil && t.alpha.kind == 'c' && !(plain && t.alpha.fixed) {
		return t
	}
	return &colorTree{kind: 's', shade: t.numbers(nil, comma)}
}

// apart puts spaces between a function and what follows it at once.
func apart(s string) string {
	depth := 0
	for i := 0; i+1 < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 && !isSpace(s[i+1]) {
				s = s[:i+1] + " " + s[i+1:]
			}
		}
	}
	return s
}

func readChannel(w string, hue bool, names string) (channel, bool) {
	c := channel{s: w}
	if w == "none" {
		c.kind = '0'
		return c, true
	}
	if n := numberLen(w); n > 0 {
		v, err := strconv.ParseFloat(w[:n], 64)
		if err != nil && !math.IsInf(v, 0) {
			return c, false
		}
		c.kind, c.of, c.v = 'n', 'n', v
		switch unit := w[n:]; {
		case unit == "":
		case unit == "%" && !hue:
			c.kind, c.of = '%', '%'
		case hue:
			s, ok := unitOf(v, unit, true)
			if !ok || s.kind != sumAngle {
				return c, false
			}
			c.v = s.v * 180 / math.Pi
		default:
			return c, false
		}
		return c, true
	}
	if names != "" && slices.Contains(strings.Fields(names), w) {
		c.kind = 'k'
		return c, true
	}
	open := strings.IndexByte(w, '(')
	if open < 0 || !mathNames[w[:open]] {
		return c, false
	}
	known := map[string]float64{}
	for _, n := range strings.Fields(names) {
		known[n] = 1
	}
	s, ok := workOut(replaceWords(w, known), true)
	switch {
	case !ok:
		return c, false
	case s.kind == sumNumber, s.kind == sumAngle && hue:
		c.of = 'n'
	case s.kind == sumPercent && !hue:
		c.of = '%'
	default:
		return c, false
	}
	c.kind = 'c'
	if names == "" {
		_, c.fixed = workOut(w, false)
	}
	return c, true
}

// workOut is what a calculation gives. With loose, lengths that depend on the
// element are taken to be what they are where nothing is set.
func workOut(w string, loose bool) (sum, bool) {
	p := sumParser{s: w, loose: loose}
	s, ok := p.term()
	return s, ok && p.i == len(w)
}

// numbers is the shade that the numbers of t make. known are those of the
// color it comes from.
func (t *colorTree) numbers(from *shade, comma bool) shade {
	var known map[string]float64
	names := map[string]int{"alpha": 3}
	if from != nil {
		known = map[string]float64{"alpha": from.a}
		if t.sp != nil {
			for i, n := range strings.Fields(t.sp.names) {
				names[n], known[n] = i, from.v[i]
			}
		}
	}
	value := func(c channel, full float64) (float64, bool) {
		switch c.kind {
		case '0':
			return 0, true
		case 'n':
			return c.v, false
		case '%':
			return c.v / 100 * full, false
		}
		w := c.s
		for { // calc(r) is r
			in, ok := strings.CutPrefix(w, "calc(")
			if !ok || closeParen(w, 4) != len(w)-1 {
				break
			}
			if w = strings.TrimSpace(in[:len(in)-1]); strings.IndexByte(w, '(') < 0 {
				break
			}
		}
		if i, ok := names[w]; ok && from != nil {
			return known[w], from.none[i]
		}
		s, _ := workOut(replaceWords(c.s, known), true)
		switch {
		case math.IsNaN(s.v):
			s.v = 0
		case s.kind == sumPercent:
			s.v = s.v / 100 * full
		case s.kind == sumAngle:
			s.v *= 180 / math.Pi
		}
		return s.v, false
	}
	var v [3]float64
	var none [4]bool
	for i, c := range t.ch {
		if v[i], none[i] = value(c, t.sp.full[i]); none[i] {
			continue
		}
		switch {
		case i == t.sp.hue:
			if math.IsInf(v[i], 0) {
				v[i] = 0
			}
			v[i] = turn(v[i])
		case t.sp == rgb255 && (from == nil || math.IsInf(v[i], 0)):
			v[i] = min(max(v[i], 0), 255)
		case (t.sp == hslSpace || t.sp == hwbSpace) && from == nil:
			if v[i] = max(v[i], 0); comma {
				v[i] = min(v[i], 100)
			}
		}
	}
	a := 1.0
	switch {
	case t.alpha != nil:
		a, none[3] = value(*t.alpha, 1)
		if a = min(max(a, 0), 1); comma {
			a = math.Round(a*255) / 255
		}
	case from != nil:
		a, none[3] = from.a, from.none[3]
	}
	if t.kind == 'a' {
		out := *from
		out.a, out.none[3] = a, none[3]
		return out
	}
	return newShade(t.sp, v, a, none)
}

// readMix reads what is in color-mix().
func readMix(s string) *colorTree {
	parts := splitTopCommas(s)
	t := &colorTree{kind: 'm', sp: oklabSpace}
	if f := strings.Fields(parts[0]); len(f) > 1 && f[0] == "in" {
		n := 0
		if t.sp, t.way, n = mixSpace(f[1:]); n != len(f)-1 || t.sp == nil {
			return nil
		}
		parts = parts[1:]
	}
	if len(parts) != 2 {
		return nil
	}
	for _, p := range parts {
		words := tokenize(apart(p))
		var share *channel
		if len(words) == 2 {
			for i, w := range words {
				if c, ok := readChannel(w, false, ""); ok && c.of == '%' {
					if c.kind == '%' && (c.v < 0 || c.v > 100) {
						return nil
					}
					share, words = &c, []string{words[1-i]}
					break
				}
			}
		}
		if len(words) != 1 {
			return nil
		}
		of := readColor(words[0])
		if of == nil {
			return nil
		}
		t.parts, t.shares = append(t.parts, of), append(t.shares, share)
	}
	return t
}

// resolve is the color that t is on an element whose text has the color
// current.
func (t *colorTree) resolve(dark bool, current shade) shade {
	switch t.kind {
	case 's':
		return t.shade
	case 'w':
		c, own, _ := parsePlainColor(t.word, dark, color.NRGBA{})
		if own {
			return current
		}
		return shadeOf(c)
	case 'u':
		return t.numbers(nil, false)
	case 'l':
		if dark {
			return t.parts[1].resolve(dark, current)
		}
		return t.parts[0].resolve(dark, current)
	case 'r':
		from := t.parts[0].resolve(dark, current).toMix(t.sp)
		return t.numbers(&from, false)
	case 'a':
		from := t.parts[0].resolve(dark, current)
		return t.numbers(&from, false)
	case 'c':
		c := t.parts[0].resolve(dark, current).color()
		l := srgbXYZ.mul(each([3]float64{float64(c.R) / 255, float64(c.G) / 255, float64(c.B) / 255}, srgbLinear))[1]
		if (l+0.05)/0.05 > 1.05/(l+0.05) {
			return shadeOf(color.NRGBA{A: 255})
		}
		return shadeOf(color.NRGBA{255, 255, 255, 255})
	}
	share := [2]float64{-1, -1}
	for i, s := range t.shares {
		if s != nil {
			v := s.v
			if s.kind == 'c' {
				x, _ := workOut(s.s, true)
				v = x.v
			}
			share[i] = min(max(v, 0), 100) / 100
		}
	}
	all := share[0] + share[1]
	switch {
	case share[0] < 0 && share[1] < 0:
		share, all = [2]float64{0.5, 0.5}, 1
	case share[0] < 0:
		share[0], all = 1-share[1], 1
	case share[1] < 0:
		share[1], all = 1-share[0], 1
	}
	p := 0.5
	if all > 0 {
		p = share[1] / all
	}
	out := t.sp.mix(t.way, t.parts[0].resolve(dark, current), t.parts[1].resolve(dark, current), p)
	out.a *= min(all, 1)
	return out
}

// used is resolve, but what was made from other colors isn't one of the old
// ones.
func (t *colorTree) used(dark bool, current shade) shade {
	switch t.kind {
	case 'l':
		if dark {
			return t.parts[1].used(dark, current)
		}
		return t.parts[0].used(dark, current)
	case 'r', 'm', 'a':
		if s := t.resolve(dark, current); s.old() {
			return s.in(rgbSpaces["srgb"])
		} else {
			return s
		}
	}
	return t.resolve(dark, current)
}

// text is t as it stands in a style. sums writes a calculation.
func (t *colorTree) text(sums func(string) string) string {
	if t.kind == 'w' {
		return t.word
	}
	if t.kind == 's' {
		return t.shade.text()
	}
	one := func(c channel, full float64, i int) string {
		switch {
		case t.kind == 'u' && (c.kind == 'n' || c.kind == '%' || t.sp == rgb255 && c.fixed):
			v := c.v
			if c.kind == 'c' {
				s, _ := workOut(c.s, false)
				v = s.v
			}
			if c.of == '%' {
				v = v / 100 * full
			}
			switch {
			case i == 3:
				v = min(max(v, 0), 1)
			case t.sp == rgb255:
				v = min(max(v, 0), 255)
			case i == 0 && (t.sp.kin() == 'a' || t.sp.kin() == 'c'):
				v = min(max(v, 0), full)
			case i == 1 && (t.sp.kin() == 'c' || t.sp.kin() == 'h'):
				v = max(v, 0)
			}
			return colorDigits(v)
		case c.kind == 'c':
			if s, ok := workOut(c.s, false); ok {
				v, unit := s.v, ""
				switch s.kind {
				case sumPercent:
					unit = "%"
				case sumAngle:
					v, unit = v*180/math.Pi, "deg"
				}
				if !math.IsNaN(v) && !math.IsInf(v, 0) {
					return "calc(" + colorDigits(v) + unit + ")"
				}
			}
			return sums(c.s)
		case c.kind == 'n' && numberLen(c.s) == len(c.s):
			return colorDigits(c.v)
		case c.kind == '%':
			return colorDigits(c.v) + "%"
		}
		return c.s
	}
	var b strings.Builder
	switch t.kind {
	case 'l':
		return "light-dark(" + t.parts[0].text(sums) + ", " + t.parts[1].text(sums) + ")"
	case 'c':
		return "contrast-color(" + t.parts[0].text(sums) + ")"
	case 'a':
		return "alpha(from " + t.parts[0].text(sums) + " / " + one(*t.alpha, 1, 3) + ")"
	case 'm':
		b.WriteString("color-mix(")
		if t.sp != oklabSpace || t.way != "" && t.way != "shorter" {
			b.WriteString("in " + shadeSpace(t.sp))
			if t.way != "" && t.way != "shorter" {
				b.WriteString(" " + t.way + " hue")
			}
			b.WriteString(", ")
		}
		x, y := t.shares[0], t.shares[1]
		if (x == nil || x.kind == '%') && (y == nil || y.kind == '%') {
			if x == nil && y != nil {
				x = &channel{kind: '%', v: 100 - y.v}
			} else if y == nil && x != nil {
				y = &channel{kind: '%', v: 100 - x.v}
			}
			if x != nil && x.v == 50 && y.v == 50 {
				x, y = nil, nil
			}
		}
		for i, c := range [2]*channel{x, y} {
			if i > 0 {
				b.WriteString(", ")
			}
			if b.WriteString(t.parts[i].text(sums)); c != nil {
				b.WriteString(" " + one(*c, 1, 3))
			}
		}
		b.WriteByte(')')
		return b.String()
	}
	name := shadeSpace(t.sp)
	in := colorFuncs[name] == nil
	if in {
		b.WriteString("color(")
	} else {
		b.WriteString(name + "(")
	}
	if t.kind == 'r' {
		b.WriteString("from " + t.parts[0].text(sums) + " ")
	}
	if in {
		b.WriteString(name + " ")
	}
	for i, c := range t.ch {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(one(c, t.sp.full[i], i))
	}
	if t.alpha != nil {
		if a := one(*t.alpha, 1, 3); t.kind == 'r' || a != "1" {
			b.WriteString(" / " + a)
		}
	}
	b.WriteByte(')')
	return b.String()
}

// ColorText is a color as style.color gives it back. sums writes what is in
// calc() and the like.
func ColorText(s string, sums func(string) string) (string, bool) {
	t := readColor(s)
	if t == nil {
		return "", false
	}
	return t.text(sums), true
}

// shadeProps are the properties whose color a script may read as it was
// written, besides color itself.
var shadeProps = [...]propID{propBackgroundColor, propBorderTopColor, propBorderRightColor, propBorderBottomColor, propBorderLeftColor,
	propOutlineColor, propDecorationColor, propCaretColor, propAccentColor, propTextFill, propTextStrokeColor, propColumnRuleColor}

// shade reads a color that rgb() can't say, nil if s is another one.
func (st *Style) shade(s string) *shade {
	if open := strings.IndexByte(s, '('); open < 0 || strings.EqualFold(s[:min(open, 3)], "rgb") && !strings.ContainsAny(s, "fFnN") {
		return nil // neither from nor none
	}
	t := readColor(s)
	if t == nil {
		return nil
	}
	if sh := t.used(st.UsedDarkScheme, st.inkShade()); !sh.old() {
		return &sh
	}
	return nil
}

func (st *Style) inkShade() shade {
	if sh := st.Shades[propColor]; sh != nil {
		return *sh
	}
	return shadeOf(st.Color)
}

// computeShades notes the colors that rgb() can't say. val is the value of a
// property, "" if it has none.
func (st *Style) computeShades(val func(propID) string) {
	ink := st.Shades[propColor]
	for _, id := range shadeProps {
		s := val(id)
		if id == propCaretColor && strings.EqualFold(s, "auto") {
			s = "currentcolor"
		}
		switch {
		case strings.EqualFold(s, "currentcolor"), s == "" && id != propBackgroundColor && id != propAccentColor:
			if ink != nil {
				st.setShade(id, ink)
			}
		case s != "":
			if sh := st.shade(s); sh != nil {
				st.setShade(id, sh)
			}
		}
	}
}

// colorText is what a script reads of the color of a property, which is c.
func (st *Style) colorText(id propID, c color.NRGBA) string {
	if sh := st.Shades[id]; sh != nil && sh.color() == c {
		return sh.text()
	}
	return cssColor(c)
}

func (st *Style) ink() string { return st.colorText(propColor, st.Color) }

func (st *Style) setShade(id propID, sh *shade) {
	if st.Shades == nil {
		st.Shades = map[propID]*shade{}
	}
	st.Shades[id] = sh
}

// inkOnly is what st's children have of its Shades.
func (st *Style) inkOnly() map[propID]*shade {
	if sh := st.Shades[propColor]; sh != nil {
		return map[propID]*shade{propColor: sh}
	}
	return nil
}

var borderColorProps = [4]propID{propBorderTopColor, propBorderRightColor, propBorderBottomColor, propBorderLeftColor}

// colorOf is what a script reads of the color s on st.
func (st *Style) colorOf(s string) (string, bool) {
	t := readColor(s)
	if t == nil {
		return "", false
	}
	return t.used(st.UsedDarkScheme, st.inkShade()).text(), true
}

// shadeOf is the color of a property, which c is without what rgb() can't say.
func (st *Style) shadeOf(id propID, c color.NRGBA) shade {
	if sh := st.Shades[id]; sh != nil && sh.color() == c {
		return *sh
	}
	return shadeOf(c)
}

// changeShade is for a copy of a style, whose Shades are still those of the
// other.
func (st *Style) changeShade(id propID, sh shade) {
	if st.Shades = maps.Clone(st.Shades); sh.old() {
		delete(st.Shades, id)
	} else {
		st.setShade(id, &sh)
	}
}

// mixShades is the color k of the way from a to b in an animation: in rgb()
// if both are old, else in oklab().
func mixShades(a, b shade, k float64) shade {
	if a.old() && b.old() {
		a, b = a.in(rgb255), b.in(rgb255)
		out := shade{sp: rgb255, a: min(1, max(0, mixed(a.a, b.a, k)))}
		if out.a > 0 {
			for i := range out.v {
				out.v[i] = min(255, max(0, mixed(a.v[i]*a.a, b.v[i]*b.a, k)/out.a))
			}
		}
		return out
	}
	return oklabSpace.mix("", a, b, k)
}

// skiaSRGB is the inverse of SkNamedGamut::kSRGB, from XYZ with the white D50.
var skiaSRGB = (&matrix{{0.436065674, 0.385147095, 0.143066406}, {0.222488403, 0.716873169, 0.060607910}, {0.013916016, 0.097076416, 0.714096069}}).inverse()

// ColorParts are the red, green, blue and alpha of a computed color, from 0 to 1 in
// sRGB; what sRGB doesn't have is below or above that.
func ColorParts(s string) (parts [4]float64, ok bool) {
	t := readColor(s)
	if t == nil || t.kind != 's' {
		return parts, false
	}
	v, sp := t.shade.v, t.shade.sp
	switch sp {
	case rgb255:
	case labSpace, lchSpace, rgbSpaces["xyz-d50"], rgbSpaces["prophoto-rgb"]:
		// These go to sRGB by way of Skia, whose sRGB is a little different.
		xyz := d65D50.mul(srgbXYZ.mul(sp.to(v)))
		if sp == labSpace || sp == lchSpace { // for them Blink has another white
			xyz[0] *= .9642 / (.3457 / .3585)
			xyz[2] *= .8251 / ((1 - .3457 - .3585) / .3585)
		}
		v = each(skiaSRGB.mul(xyz), func(x float64) float64 { return srgbBent(x) * 255 })
	default:
		v = rgb255.from(sp.to(v))
	}
	return [4]float64{v[0] / 255, v[1] / 255, v[2] / 255, t.shade.a}, true
}
