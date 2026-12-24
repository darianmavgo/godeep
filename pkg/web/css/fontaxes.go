package css

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

// Axes are what a style asks of a variable font besides its weight.
type Axes struct {
	Settings string  // font-variation-settings as getComputedStyle has them, "" for normal
	Wide     float64 // font-stretch in percent less 100
	Plain    bool    // font-optical-sizing: none
}

// fontAxes reads a value of font-variation-settings: names and numbers in the
// order in which they are written.
func fontAxes(val string) (tags []string, values []float64, ok bool) {
	val = strings.TrimSpace(val)
	if strings.EqualFold(val, "normal") {
		return nil, nil, true
	}
	for _, f := range splitTopCommas(val) {
		f = strings.TrimSpace(f)
		if len(f) < 7 || f[0] != '"' && f[0] != '\'' || f[5] != f[0] {
			return nil, nil, false
		}
		tag := f[1:5]
		for i := range len(tag) {
			if tag[i] < ' ' || tag[i] > '~' {
				return nil, nil, false
			}
		}
		v, ok := EvalCalcNumber(f[6:])
		if !ok {
			return nil, nil, false
		}
		tags, values = append(tags, tag), append(values, v)
	}
	return tags, values, true
}

// writtenAxes is a value of font-variation-settings as style.fontVariationSettings has it.
func writtenAxes(val string) (string, bool) {
	tags, values, ok := fontAxes(val)
	if !ok || len(tags) == 0 {
		return "normal", ok
	}
	out := make([]string, len(tags))
	for i, f := range splitTopCommas(val) {
		n := cssNumber(values[i])
		if strings.Contains(strings.ToLower(strings.TrimSpace(f)[6:]), "calc(") {
			n = "calc(" + n + ")"
		}
		out[i] = "\"" + tags[i] + "\" " + n
	}
	return strings.Join(out, ", "), true
}

func axesText(tags []string, values []float64) string {
	out := make([]string, len(tags))
	for i := range tags {
		out[i] = `"` + tags[i] + `" ` + cssNumber(values[i])
	}
	return strings.Join(out, ", ")
}

// axesOf is a value of font-variation-settings as getComputedStyle has it: by
// name, each once with its last number. "" is normal.
func axesOf(val string) (string, bool) {
	tags, values, ok := fontAxes(val)
	last := map[string]float64{}
	for i, t := range tags {
		last[t] = values[i]
	}
	tags = slices.Sorted(maps.Keys(last))
	values = values[:0]
	for _, t := range tags {
		values = append(values, last[t])
	}
	return axesText(tags, values), ok
}

// mixAxes is at the part k of the way from a to b, which have to name the same
// axes; else it changes half way.
func mixAxes(a, b string, k float64) string {
	ta, va, _ := fontAxes(cmp.Or(a, "normal"))
	tb, vb, _ := fontAxes(cmp.Or(b, "normal"))
	if len(ta) > 0 && slices.Equal(ta, tb) {
		for i := range va {
			va[i] = mixed(va[i], vb[i], k)
		}
		return axesText(ta, va)
	}
	if k < 0.5 {
		return a
	}
	return b
}

// FontStretch is what a keyword of font-stretch stands for, in percent.
func FontStretch(word string) float64 {
	if v, ok := fontWide(word); ok {
		return v
	}
	return 100
}

// fontWide reads a value of font-stretch, in percent.
func fontWide(val string) (float64, bool) {
	val = strings.ToLower(strings.TrimSpace(val))
	if p, ok := stretches[val]; ok {
		val = p
	}
	if s, ok := strings.CutPrefix(val, "calc("); ok && strings.HasSuffix(s, ")") {
		v, ok := evalCalcExpr(s[:len(s)-1], RootFontSize, 100)
		return max(v, 0), ok
	}
	if !strings.HasSuffix(val, "%") {
		return 0, false
	}
	v, ok := plainNumber(strings.TrimSuffix(val, "%"))
	return v, ok && v >= 0
}
