package css

import (
	"math"
	"strings"
)

// quoted is a string of CSS.
func inQuotes(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\a `).Replace(s) + `"`
}

// snapped is v in layout's units, unless l says it in pixels.
func snapped(l Length, v float64) float64 {
	if l.Unit != UnitPercent && l.Unit != UnitCalc {
		return v
	}
	return math.Trunc(v*64+math.Copysign(1e-6, v)) / 64
}

// inPx is l in pixels, if that doesn't depend on a box.
func (st *Style) inPx(l Length) Length {
	switch l.Unit {
	case UnitPx, UnitPercent, UnitAuto, UnitMinContent, UnitMaxContent, UnitFitContent, UnitStretch:
		return l
	case UnitCalc:
		if l.OfRoom() {
			l.Expr = st.sumText(l.Expr)
			return l
		}
	}
	if v, ok := st.px(l, 0); ok {
		return Length{Unit: UnitPx, Value: v}
	}
	return l
}

// sumText is a calc() with its lengths in pixels.
func (st *Style) sumText(expr string) string {
	name, in, ok := strings.Cut(expr, "(")
	if !ok || !strings.HasSuffix(in, ")") {
		return expr
	}
	in = st.wordsOf(in[:len(in)-1], false)
	if name == "calc" {
		in = percentFirst(in)
	}
	return name + "(" + in + ")"
}

// percentFirst is a sum of a length and a percentage in Chromium's order.
func percentFirst(sum string) string {
	f := strings.Fields(sum)
	if len(f) != 3 || strings.ContainsAny(sum, "()*/") || strings.HasSuffix(f[0], "%") || !strings.HasSuffix(f[2], "%") {
		return sum
	}
	switch f[1] {
	case "+":
		return f[2] + " + " + f[0]
	case "-":
		if rest, ok := strings.CutPrefix(f[2], "-"); ok {
			return rest + " + " + f[0]
		}
		return "-" + f[2] + " + " + f[0]
	}
	return sum
}

// tracks is the size of rows or columns as it was declared.
func (st *Style) tracks(prop, val, none string) string {
	if val == "" {
		return none
	}
	if v, ok := st.valueOf(prop, val); ok {
		return v
	}
	return val
}

// genericFamilies are the names of fonts that are words.
var genericFamilies = " serif sans-serif cursive fantasy monospace system-ui math ui-serif ui-sans-serif ui-monospace ui-rounded -webkit-body "

// familyText writes the names of fonts, in quotes if they need them.
func familyText(val string) string {
	names := splitTopCommas(val)
	for i, name := range names {
		name = strings.TrimSpace(name)
		was := name
		if len(name) > 1 && (name[0] == '"' || name[0] == '\'') {
			name = name[1 : len(name)-1]
		}
		generic := strings.Contains(genericFamilies, " "+strings.ToLower(name)+" ")
		switch {
		case generic && was == name:
			name = strings.ToLower(name)
		case generic || !plainName(name):
			name = inQuotes(strings.ReplaceAll(name, `\"`, `"`))
		}
		names[i] = name
	}
	return strings.Join(names, ", ")
}

// plainName reports whether s is one word that needs no quotes.
func plainName(s string) bool {
	for i, c := range s {
		digit := c >= '0' && c <= '9'
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '-' || c >= 0x80 || digit) || digit && (i == 0 || i == 1 && s[0] == '-') {
			return false
		}
	}
	return s != "" && s != "-"
}

// px is l in pixels in text of this size, in the window that st is for.
func (st *Style) px(l Length, base float64) (float64, bool) {
	w, h := st.Window()
	return ResolveViewport(l, st.FontSize, base, w, h)
}
