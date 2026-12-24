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

// At is how far the change is after the part t of its time.
func (e Ease) At(t float64) float64 {
	switch e.kind {
	case easeLinear:
		return t
	case easeSteps:
		return min(1, (math.Floor(t*e.x1+1e-9)+e.y1)/e.x2)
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
	if t <= 0 || t >= 1 {
		return min(1, max(0, t))
	}
	on := func(a, b, u float64) float64 { return u * (3*(1-u)*((1-u)*a+u*b) + u*u) }
	lo, hi := 0.0, 1.0
	for range 30 {
		if mid := (lo + hi) / 2; on(e.x1, e.x2, mid) < t {
			lo = mid
		} else {
			hi = mid
		}
	}
	return on(e.y1, e.y2, (lo+hi)/2)
}
