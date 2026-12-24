package css

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// fontVariants are the parts of font-variant that are supported.
var fontVariants = []string{"font-variant-caps", "font-variant-numeric", "font-variant-ligatures"}

// numericTags and ligatureTags say what the words of font-variant-numeric and
// font-variant-ligatures ask of a font. Of the words with the same group there
// is only one in a value.
var (
	numericTags = map[string]fontWord{
		"lining-nums": {1, `"lnum"`}, "oldstyle-nums": {1, `"onum"`},
		"proportional-nums": {2, `"pnum"`}, "tabular-nums": {2, `"tnum"`},
		"diagonal-fractions": {3, `"frac"`}, "stacked-fractions": {3, `"afrc"`},
		"ordinal": {4, `"ordn"`}, "slashed-zero": {5, `"zero"`},
	}
	ligatureTags = map[string]fontWord{
		"none":             {0, `"liga" 0, "clig" 0, "dlig" 0, "hlig" 0, "calt" 0`},
		"common-ligatures": {1, `"liga", "clig"`}, "no-common-ligatures": {1, `"liga" 0, "clig" 0`},
		"discretionary-ligatures": {2, `"dlig"`}, "no-discretionary-ligatures": {2, `"dlig" 0`},
		"historical-ligatures": {3, `"hlig"`}, "no-historical-ligatures": {3, `"hlig" 0`},
		"contextual": {4, `"calt"`}, "no-contextual": {4, `"calt" 0`},
	}
)

type fontWord struct {
	group int // from 1, or 0 for a word that stands alone
	tags  string
}

// fontWords checks a value made of words and returns it, "" for normal.
func fontWords(val string, words map[string]fontWord) (string, bool) {
	all := strings.Fields(strings.ToLower(val))
	if len(all) == 1 && all[0] == "normal" {
		return "", true
	}
	seen := 0
	for _, w := range all {
		f, ok := words[w]
		if !ok || seen&(1<<f.group) != 0 || f.group == 0 && len(all) > 1 {
			return "", false
		}
		seen |= 1 << f.group
	}
	slices.SortFunc(all, func(a, b string) int { return words[a].group - words[b].group })
	return strings.Join(all, " "), len(all) > 0
}

// fontVariant takes the shorthand font-variant apart.
func fontVariant(val string) (caps, numeric, ligatures string) {
	var nums, ligas []string
	caps = "normal"
	for _, w := range strings.Fields(strings.ToLower(val)) {
		if w == "small-caps" || w == "all-small-caps" {
			caps = w
		} else if _, ok := numericTags[w]; ok {
			nums = append(nums, w)
		} else if _, ok := ligatureTags[w]; ok {
			ligas = append(ligas, w)
		}
	}
	return caps, strings.Join(append(nums, "normal")[:max(len(nums), 1)], " "), strings.Join(append(ligas, "normal")[:max(len(ligas), 1)], " ")
}

// plainFont gives the properties their first values that the shorthand font
// sets without a way to say them.
func plainFont(caps, wide string, imp bool, order *int, out *[]Decl) {
	emit("font-variant-caps", caps, imp, order, out)
	emit("font-variant-numeric", "normal", imp, order, out)
	emit("font-variant-ligatures", "normal", imp, order, out)
	emit("font-feature-settings", "normal", imp, order, out)
	emit("font-variation-settings", "normal", imp, order, out)
	emit("font-optical-sizing", "auto", imp, order, out)
	emit("font-stretch", wide, imp, order, out)
}

// fontFeatures checks a value of font-feature-settings and returns it as
// getComputedStyle does: "" for normal, in the order of the names and without
// the number 1.
func fontFeatures(val string) (string, bool) {
	if strings.EqualFold(strings.TrimSpace(val), "normal") {
		return "", true
	}
	set := map[string]int{}
	for f := range strings.SplitSeq(val, ",") {
		f = strings.TrimSpace(f)
		if len(f) < 6 || f[0] != '"' && f[0] != '\'' || f[5] != f[0] {
			return "", false
		}
		tag := f[1:5]
		for i := range len(tag) {
			if tag[i] < ' ' || tag[i] > '~' {
				return "", false
			}
		}
		n := 1
		switch v := strings.ToLower(strings.TrimSpace(f[6:])); v {
		case "", "on":
		case "off":
			n = 0
		default:
			var err error
			if n, err = strconv.Atoi(v); err != nil || n < 0 {
				return "", false
			}
		}
		set[tag] = n
	}
	var out []string
	for _, tag := range slices.Sorted(maps.Keys(set)) {
		f := `"` + tag + `"`
		if set[tag] != 1 {
			f += " " + strconv.Itoa(set[tag])
		}
		out = append(out, f)
	}
	return strings.Join(out, ", "), true
}

// Features are all features that the style asks of a font, written as in
// font-feature-settings. Later ones win.
func (st *Style) Features() string {
	if st.FontNumeric == "" && st.FontLigatures == "" {
		return st.FontFeatures
	}
	var out []string
	for w := range strings.FieldsSeq(st.FontLigatures) {
		out = append(out, ligatureTags[w].tags)
	}
	for w := range strings.FieldsSeq(st.FontNumeric) {
		out = append(out, numericTags[w].tags)
	}
	if st.FontFeatures != "" {
		out = append(out, st.FontFeatures)
	}
	return strings.Join(out, ", ")
}

// FontValue checks a value of font-feature-settings, font-variant-numeric or
// font-variant-ligatures and returns it as getComputedStyle does.
func FontValue(prop, val string) (string, bool) {
	var ok bool
	switch prop {
	case "font-variation-settings":
		return writtenAxes(val)
	case "font-optical-sizing":
		val = strings.ToLower(strings.TrimSpace(val))
		return val, val == "auto" || val == "none"
	case "font-stretch":
		v, ok := fontWide(val)
		switch val = strings.ToLower(strings.TrimSpace(val)); {
		case stretches[val] != "":
		case strings.HasPrefix(val, "calc"):
			val = "calc(" + cssNumber(v) + "%)"
		default:
			val = cssNumber(v) + "%"
		}
		return val, ok
	case "font-variant-numeric":
		val, ok = fontWords(val, numericTags)
	case "font-variant-ligatures":
		val, ok = fontWords(val, ligatureTags)
	default:
		val, ok = fontFeatures(val)
	}
	return cmp.Or(val, "normal"), ok
}
