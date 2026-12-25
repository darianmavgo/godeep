package css

import (
	"math"
	"strconv"
	"strings"
)

// lengthSum is a length as a computed value has it: pixels and a part of what
// percentages go by. percents is whether it has any, be it none of them.
type lengthSum struct {
	px, percent float64
	percents    bool
}

// sumOf is l as a sum. It reports false for words, and for calculations that
// aren't one, or that go by something else than pixels and percentages.
func sumOf(l Length) (lengthSum, bool) {
	switch l.Unit {
	case UnitPx:
		return lengthSum{px: l.Value}, true
	case UnitPercent:
		return lengthSum{percent: l.Value, percents: true}, true
	case UnitCalc:
	default:
		return lengthSum{}, false
	}
	percents, length := false, false
	for i := 0; i < len(l.Expr); i++ {
		c := l.Expr[i]
		switch {
		case c == '%':
			percents = true
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			end := i
			for end < len(l.Expr) && nameByte(l.Expr[end]) {
				end++
			}
			switch strings.ToLower(l.Expr[i:end]) {
			case "calc":
			case "px":
				length = true
			default:
				return lengthSum{}, false
			}
			i = end - 1
		}
	}
	if !percents && !length { // a number
		return lengthSum{}, false
	}
	at := func(base float64) float64 {
		v, ok := Resolve(l, 0, base)
		if !ok {
			return math.NaN()
		}
		return v
	}
	none, all := at(0), at(100)
	if math.IsNaN(none) || math.IsNaN(all) {
		return lengthSum{}, false
	}
	return lengthSum{px: none, percent: all - none, percents: percents}, true
}

func (a lengthSum) mix(b lengthSum, k float64) lengthSum {
	return lengthSum{mixed(a.px, b.px, k), mixed(a.percent, b.percent, k), a.percents || b.percents}
}

func (a lengthSum) length() Length {
	switch {
	case !a.percents:
		return Length{Unit: UnitPx, Value: a.px}
	case a.px == 0:
		return Length{Unit: UnitPercent, Value: a.percent}
	}
	return Length{Unit: UnitCalc, Expr: a.text()}
}

// text is a as Chromium writes it.
func (a lengthSum) text() string {
	num := func(v float64) string {
		return strconv.FormatFloat(math.Round(v*1e4)/1e4, 'f', -1, 64)
	}
	switch {
	case !a.percents:
		return num(a.px) + "px"
	case a.px == 0:
		return num(a.percent) + "%"
	case a.px < 0:
		return "calc(" + num(a.percent) + "% - " + num(-a.px) + "px)"
	}
	return "calc(" + num(a.percent) + "% + " + num(a.px) + "px)"
}

// lineWidth is the width of a border or an outline in whole pixels of the
// screen, at least one if there is any.
func lineWidth(on *Screen, v float64) float64 {
	return math.Copysign(on.wholeWidth(math.Abs(v)), v)
}

// originText is a transform-origin with its words written as percentages, and
// both of its parts.
func originText(s string) string {
	at := topFields(s)
	switch {
	case len(at) == 0:
		at = []string{"50%", "50%"}
	case len(at) == 1 && (at[0] == "top" || at[0] == "bottom"):
		at = []string{"50%", at[0]}
	case len(at) == 1:
		at = append(at, "50%")
	case at[0] == "top" || at[0] == "bottom" || at[1] == "left" || at[1] == "right":
		at[0], at[1] = at[1], at[0]
	}
	for i, v := range at[:2] {
		switch v {
		case "left", "top":
			at[i] = "0%"
		case "center":
			at[i] = "50%"
		case "right", "bottom":
			at[i] = "100%"
		}
	}
	return strings.Join(at, " ")
}

// fixed is l in pixels if it goes by the font or the window.
func (st *Style) fixed(l Length) Length {
	switch l.Unit {
	case UnitEm, UnitRem, UnitVw, UnitVh, UnitVmin, UnitVmax:
		w, h := st.on.Size()
		if v, ok := ResolveViewport(l, st.FontSize, -1, w, h); ok {
			return Length{Unit: UnitPx, Value: v}
		}
	}
	return l
}

// allSides writes the four sides of each inset(), and both parts of a pair, that
// a value leaves out, so that two values can be mixed.
func allSides(prop, v string) string {
	switch prop {
	case "mask-position", "object-position", "perspective-origin":
		at := topFields(v)
		for i := range at { // left and top are both
			if at[i] == "0px" || at[i] == "0px," {
				at[i] = "0%" + at[i][3:]
			}
		}
		return strings.Join(at, " ")
	case "border-spacing":
		if at := topFields(v); len(at) == 1 {
			return v + " " + v
		}
	case "clip-path", "shape-outside":
		args, ok := strings.CutPrefix(v, "inset(")
		if !ok || !strings.HasSuffix(args, ")") {
			return v
		}
		args, round, _ := strings.Cut(strings.TrimSuffix(args, ")"), "round")
		at := topFields(args)
		if len(at) == 0 {
			return v
		}
		for i := len(at); i < 4; i++ { // the right one stands for the left, else the first for all
			at = append(at, at[max(0, i-2)])
		}
		if round != "" {
			round = " round" + round
		}
		return "inset(" + strings.Join(at, " ") + round + ")"
	}
	return v
}

// fewSides leaves out the sides of an inset() that say what others do.
func fewSides(v string) string {
	args, ok := strings.CutPrefix(v, "inset(")
	if !ok || !strings.HasSuffix(args, ")") {
		return v
	}
	args, round, _ := strings.Cut(strings.TrimSuffix(args, ")"), " round")
	at := topFields(args)
	for n := len(at); n > 1 && at[n-1] == at[max(0, n-3)]; n-- {
		at = at[:n-1]
	}
	if round != "" {
		round = " round" + round
	}
	return "inset(" + strings.Join(at, " ") + round + ")"
}
