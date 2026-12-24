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
	x1, y1, x2, y2 float64 // of easeBezier; x1 is the number of steps of easeSteps
}

const (
	easeDefault uint8 = iota
	easeLinear
	easeBezier
	easeSteps // y1 of them are taken at the start, of x2 rises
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
		return Ease{easeBezier, 0.42, 0, 1, 1}, true
	case "ease-out":
		return Ease{easeBezier, 0, 0, 0.58, 1}, true
	case "ease-in-out":
		return Ease{easeBezier, 0.42, 0, 0.58, 1}, true
	case "step-start":
		return Ease{easeSteps, 1, 1, 1, 0}, true
	case "step-end":
		return Ease{easeSteps, 1, 0, 1, 0}, true
	}
	name, args, rest := nextFunc(s)
	if strings.TrimSpace(rest) != "" {
		return Ease{}, false
	}
	switch name {
	case "linear": // with stops, which are taken to be even
		return Ease{kind: easeLinear}, true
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
		return Ease{easeBezier, v[0], v[1], v[2], v[3]}, true
	case "steps":
		if len(args) == 0 {
			return Ease{}, false
		}
		n, err := strconv.Atoi(args[0])
		if err != nil || n < 1 {
			return Ease{}, false
		}
		e := Ease{easeSteps, float64(n), 0, float64(n), 0}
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

// At is how far the change is after the part t of its time.
func (e Ease) At(t float64) float64 {
	switch e.kind {
	case easeLinear:
		return t
	case easeSteps:
		return min(1, (math.Floor(t*e.x1+1e-9)+e.y1)/e.x2)
	case easeDefault:
		e = Ease{easeBezier, 0.25, 0.1, 0.25, 1}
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
