package css

import (
	"math"
	"strings"
)

// cornerShapes are the words for the shapes of corners, as the parameter of
// superellipse().
var cornerShapes = map[string]float64{"round": 1, "squircle": 2, "square": math.Inf(1), "bevel": 0, "scoop": -1, "notch": math.Inf(-1)}

// cornerShape reads one value of corner-shape.
func cornerShape(v string) (k float64, ok bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	if k, ok = cornerShapes[v]; ok {
		return k, true
	}
	in, ok := strings.CutPrefix(v, "superellipse(")
	if !ok || !strings.HasSuffix(in, ")") {
		return 0, false
	}
	switch in = strings.TrimSpace(in[:len(in)-1]); in {
	case "infinity":
		return math.Inf(1), true
	case "-infinity":
		return math.Inf(-1), true
	}
	return EvalCalcNumber(in)
}

// cornerBulge is how far out a corner of superellipse(k) goes on the way from its
// inside, 0, to the point of the box, 1. Shapes move by that.
func cornerBulge(k float64) float64 {
	v := math.Pow(0.5, 1/math.Pow(2, math.Abs(k)))
	if k < 0 {
		return 1 - v
	}
	return v
}

// cornerFrom is the parameter of the corner that goes out that far.
func cornerFrom(v float64) float64 {
	switch {
	case v <= 0:
		return math.Inf(-1)
	case v >= 1:
		return math.Inf(1)
	case v < 0.5:
		return -cornerFrom(1 - v)
	}
	return math.Log2(math.Log(0.5) / math.Log(v))
}

func cornerShapeText(k float64) string {
	switch {
	case math.IsInf(k, 1):
		return "superellipse(infinity)"
	case math.IsInf(k, -1):
		return "superellipse(-infinity)"
	}
	return "superellipse(" + cssNumber(k) + ")"
}

// cornerNames are the longhands of corner-shape, in the order of its values.
var cornerNames = [4]string{"corner-top-left-shape", "corner-top-right-shape", "corner-bottom-right-shape", "corner-bottom-left-shape"}

// cornerSides are the shorthands for two corners, and names that go by the
// direction of the text, which is taken to be left to right.
var cornerSides = map[string][]int{
	"corner-top-shape": {0, 1}, "corner-right-shape": {1, 2}, "corner-bottom-shape": {3, 2}, "corner-left-shape": {0, 3},
	"corner-block-start-shape": {0, 1}, "corner-inline-end-shape": {1, 2}, "corner-block-end-shape": {3, 2}, "corner-inline-start-shape": {0, 3},
	"corner-start-start-shape": {0}, "corner-start-end-shape": {1}, "corner-end-end-shape": {2}, "corner-end-start-shape": {3},
}

// expandCorners emits the longhands of a shorthand for the shapes of corners.
// It reports whether prop is one.
func expandCorners(prop, val string, imp bool, order *int, out *[]Decl) bool {
	which, ok := cornerSides[prop]
	if prop == "corner-shape" {
		which, ok = []int{0, 1, 2, 3}, true
	}
	if !ok {
		return false
	}
	v := tokenize(val)
	if parseWide(val) != notWide || strings.Contains(val, "var(") && len(v) == 1 {
		v = []string{val}
	} else if len(v) == 0 || len(v) > len(which) {
		return true
	} else {
		for _, one := range v {
			if _, ok := cornerShape(one); !ok && !strings.Contains(one, "var(") {
				return true
			}
		}
	}
	for i, at := range which {
		for i >= len(v) {
			if i -= 2; i < 0 {
				i = 0
			}
		}
		emit(cornerNames[at], v[i], imp, order, out)
	}
	return true
}
