package css

import (
	"math"
	"strconv"
	"strings"
)

// Ease is a timing function: how far a change is when a part of its time has
// gone by. The zero value is ease.
type Ease struct {
	kind           uint8
	x1, y1, x2, y2 float64       // of easeBezier; x1 is the number of steps of easeSteps
	stops          *[][2]float64 // of easeStops: a part of the time, and how far it is then
}

// Linear goes on evenly.
var Linear = Ease{kind: easeLinear}

// ParseEase reads one timing function.
func ParseEase(s string) (Ease, bool) { return parseEase(s) }

const (
	easeDefault uint8 = iota
	easeLinear
	easeBezier
	easeSteps // y1 of them are taken at the start, of x2 rises
	easeStops
)

// parseEase reads one timing function.
func parseEase(s string) (Ease, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "ease":
		return Ease{}, true
	case "linear":
		return Ease{kind: easeLinear}, true
	case "ease-in":
		return Ease{kind: easeBezier, x1: 0.42, x2: 1, y2: 1}, true
	case "ease-out":
		return Ease{kind: easeBezier, x2: 0.58, y2: 1}, true
	case "ease-in-out":
		return Ease{kind: easeBezier, x1: 0.42, x2: 0.58, y2: 1}, true
	case "step-start":
		return Ease{kind: easeSteps, x1: 1, y1: 1, x2: 1}, true
	case "step-end":
		return Ease{kind: easeSteps, x1: 1, x2: 1}, true
	}
	name, args, rest := nextFunc(s)
	if strings.TrimSpace(rest) != "" {
		return Ease{}, false
	}
	switch name {
	case "linear":
		return parseStops(args)
	case "cubic-bezier":
		var v [4]float64
		if len(args) != 4 {
			return Ease{}, false
		}
		for i, a := range args {
			f, err := strconv.ParseFloat(a, 64)
			if err != nil || i%2 == 0 && (f < 0 || f > 1) {
				return Ease{}, false
			}
			v[i] = f
		}
		return Ease{kind: easeBezier, x1: v[0], y1: v[1], x2: v[2], y2: v[3]}, true
	case "steps":
		if len(args) == 0 {
			return Ease{}, false
		}
		n, err := strconv.Atoi(args[0])
		if err != nil || n < 1 {
			return Ease{}, false
		}
		e := Ease{kind: easeSteps, x1: float64(n), x2: float64(n)}
		if len(args) > 1 {
			switch args[1] {
			case "start", "jump-start":
				e.y1 = 1
			case "jump-none":
				if n < 2 {
					return Ease{}, false
				}
				e.x2--
			case "jump-both":
				e.y1, e.x2 = 1, e.x2+1
			}
		}
		return e, true
	}
	return Ease{}, false
}

// parseStops reads the stops of linear(): how far it is then, and after it one
// or two parts of the time in percent.
func parseStops(args []string) (Ease, bool) {
	var s [][2]float64
	const none = -1e9
	for _, a := range args {
		far, at := math.NaN(), []float64(nil)
		for _, w := range strings.Fields(a) {
			num, percent := strings.CutSuffix(w, "%")
			f, err := strconv.ParseFloat(num, 64)
			switch {
			case err != nil || !percent && !math.IsNaN(far):
				return Ease{}, false
			case percent:
				at = append(at, f/100)
			default:
				far = f
			}
		}
		if math.IsNaN(far) || len(at) > 2 {
			return Ease{}, false
		}
		if at == nil {
			at = []float64{none}
		}
		for _, t := range at {
			s = append(s, [2]float64{t, far})
		}
	}
	if len(s) < 2 {
		return Ease{}, false
	}
	if s[0][0] == none {
		s[0][0] = 0
	}
	if s[len(s)-1][0] == none {
		s[len(s)-1][0] = max(1, s[0][0])
	}
	for i, from := 1, 0; i < len(s); i++ { // the others are spread evenly
		if s[i][0] == none {
			continue
		}
		s[i][0] = max(s[i][0], s[from][0])
		for j := from + 1; j < i; j++ {
			s[j][0] = s[from][0] + (s[i][0]-s[from][0])*float64(j-from)/float64(i-from)
		}
		from = i
	}
	return Ease{kind: easeStops, stops: &s}, true
}

// solve is where the curve has the time x, as near to it as Chromium's
// CubicBezier::SolveCurveX comes, whose progress scripts can read.
func (e Ease) solve(x float64) float64 {
	const near, samples = 1e-7, 10
	cx := 3 * e.x1
	bx := 3*(e.x2-e.x1) - cx
	ax := 1 - cx - bx
	at := func(t float64) float64 { return ((ax*t+bx)*t + cx) * t }
	lo, hi, t := 0.0, 1.0, x
	for i, was := 1, 0.0; i <= samples; i++ {
		v := at(float64(i) / samples)
		if x <= v {
			hi = float64(i) / samples
			lo = hi - 1.0/samples
			t = lo + (hi-lo)*(x-was)/(v-was)
			break
		}
		was = v
	}
	for range 4 {
		off := at(t) - x
		if math.Abs(off) < near {
			return t
		}
		slope := (3*ax*t+2*bx)*t + cx
		if math.Abs(slope) < near {
			break
		}
		t -= off / slope
	}
	for n := 0; n < 60 && lo < hi && math.Abs(at(t)-x) >= near; n++ {
		if x > at(t) {
			lo = t
		} else {
			hi = t
		}
		t = (lo + hi) / 2
	}
	return t
}

// eases are the curves that have a name, which they are written with.
var eases = [...]struct {
	name string
	e    Ease
}{{"ease", Ease{}}, {"linear", Linear}, {"ease-in", Ease{kind: easeBezier, x1: 0.42, x2: 1, y2: 1}}, {"ease-out", Ease{kind: easeBezier, x2: 0.58, y2: 1}},
	{"ease-in-out", Ease{kind: easeBezier, x1: 0.42, x2: 0.58, y2: 1}}}

// String is e as Chromium's scripts read it.
func (e Ease) String() string {
	for i := range eases {
		if e == eases[i].e {
			return eases[i].name
		}
	}
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	switch e.kind {
	case easeBezier:
		return "cubic-bezier(" + num(e.x1) + ", " + num(e.y1) + ", " + num(e.x2) + ", " + num(e.y2) + ")"
	case easeSteps:
		where := ""
		switch {
		case e.y1 == 1 && e.x2 == e.x1:
			where = ", start"
		case e.y1 == 1:
			where = ", jump-both"
		case e.x2 < e.x1:
			where = ", jump-none"
		}
		return "steps(" + num(e.x1) + where + ")"
	}
	var out []string
	for _, s := range *e.stops {
		out = append(out, num(s[1])+" "+num(math.Round(s[0]*1e8)/1e6)+"%")
	}
	return "linear(" + strings.Join(out, ", ") + ")"
}

// At is how far the change is after the part t of its time.
func (e Ease) At(t float64) float64 { return e.AtSide(t, false) }

// AtSide is At, and with left set what it is right before t.
func (e Ease) AtSide(t float64, left bool) float64 {
	switch e.kind {
	case easeLinear:
		return t
	case easeSteps:
		at := t * e.x1
		n := math.Floor(at + 1e-9)
		if left && math.Abs(at-n) < 1e-9 {
			n--
		}
		n += e.y1
		if t >= 0 {
			n = max(0, n)
		}
		if t <= 1 {
			n = min(e.x2, n)
		}
		return n / e.x2
	case easeStops:
		s, i := *e.stops, 1
		for i < len(s)-1 && s[i][0] <= t {
			i++
		}
		a, b := s[i-1], s[i]
		if a[0] == b[0] {
			if t < a[0] {
				return a[1]
			}
			return b[1]
		}
		return a[1] + (b[1]-a[1])*(t-a[0])/(b[0]-a[0])
	case easeDefault:
		e = Ease{kind: easeBezier, x1: 0.25, y1: 0.1, x2: 0.25, y2: 1}
	}
	switch { // it goes on straight past its ends
	case t < 0:
		switch {
		case e.x1 > 0:
			return t * e.y1 / e.x1
		case e.y1 == 0 && e.x2 > 0:
			return t * e.y2 / e.x2
		case e.y1 == 0 && e.y2 == 0:
			return t
		}
		return 0
	case t > 1:
		switch {
		case e.x2 < 1:
			return 1 + (t-1)*(e.y2-1)/(e.x2-1)
		case e.y2 == 1 && e.x1 < 1:
			return 1 + (t-1)*(e.y1-1)/(e.x1-1)
		case e.y2 == 1 && e.y1 == 1:
			return t
		}
		return 1
	case t == 0 || t == 1:
		return t
	}
	on := func(a, b, u float64) float64 { return u * (3*(1-u)*((1-u)*a+u*b) + u*u) }
	return on(e.y1, e.y2, e.solve(t))
}
