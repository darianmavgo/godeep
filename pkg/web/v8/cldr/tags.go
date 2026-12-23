package cldr

import (
	"slices"
	"strings"
	"sync"
)

// Tag is what language data depends on in a language tag.
type Tag struct {
	Lang, Script, Region string
	Variants             []string
}

// likely has the paths of ICU's likely subtags: "zh-Hant-*" to
// "zh-Hant-TW", and the starts of the paths, which have no value.
var likely = sync.OnceValue(func() map[string]string {
	m := map[string]string{}
	for k, v := range load().likely {
		m[k] = v
		for i := strings.LastIndexByte(k, '-'); i > 0; i = strings.LastIndexByte(k[:i], '-') {
			if _, ok := m[k[:i]]; !ok {
				m[k[:i]] = ""
			}
		}
	}
	return m
})

// Maximize adds the likely script and region (UTS 35), as ICU's
// LikelySubtags::maximize does. It says whether the data knows the tag.
func (t Tag) Maximize() (Tag, bool) {
	lang, script, region := t.Lang, t.Script, t.Region
	if lang == "und" {
		lang = ""
	}
	if script == "Zzzz" {
		script = ""
	}
	if region == "ZZ" {
		region = ""
	}
	if lang != "" && script != "" && region != "" {
		return t, true
	}
	m := likely()
	// step follows a subtag from a state. The result is "" for a state with
	// more to come, "1" if the script does not matter, or a tag.
	step := func(state, s string) (next, val string, ok bool) {
		if s == "" {
			s = "*"
		}
		if state != "" {
			s = state + "-" + s
		}
		val, ok = m[s]
		return s, val, ok
	}
	state, val, ok := step("", lang)
	known, keepLang := ok, true
	if ok {
		keepLang = lang != ""
	} else {
		state = ""
	}
	from := state
	if !ok {
		from = "*"
	}
	keepScript := script != ""
	if ok && script != "" {
		known = true
	}
	if val == "1" {
		val = ""
	} else if val == "" {
		next, v, ok := step(from, script)
		switch {
		case ok:
			state, val = next, v
			from = next
		case state == "":
			from = "*-*"
		default:
			state, val, _ = step(state, "")
			from = state
		}
		if !ok {
			keepScript = true
		}
	}
	keepRegion := region != ""
	if val == "" {
		_, v, ok := step(from, region)
		switch {
		case ok:
			val = v
			keepRegion = region != "" && !macro(region)
			if keepRegion && lang == "" {
				known = true
			}
		case state == "":
			val, keepRegion = m["*-*-*"], true
		default:
			if _, v, ok = step(state, ""); ok {
				val, keepRegion = v, true
				break
			}
			// und-Latn: go by the region alone.
			keepLang = lang != ""
			if _, v, ok = step("*-*", region); !ok {
				v = m["*-*-*"]
			}
			val = v
		}
	}
	p := strings.Split(val, "-")
	if len(p) != 3 {
		return t, false
	}
	if lang == "" {
		lang = "und"
	}
	if !keepLang {
		lang = p[0]
	}
	if !keepScript {
		script = p[1]
	}
	if !keepRegion {
		region = p[2]
	}
	return Tag{lang, script, region, t.Variants}, known
}

func macro(region string) bool { return region[0] >= '0' && region[0] <= '9' }

// Minimize removes the script and region that Maximize would add again.
func (t Tag) Minimize() Tag {
	m, ok := t.Maximize()
	if !ok {
		return t
	}
	for _, s := range []Tag{{Lang: m.Lang}, {Lang: m.Lang, Region: m.Region}, {Lang: m.Lang, Script: m.Script}} {
		if x, ok := s.Maximize(); ok && x.Lang == m.Lang && x.Script == m.Script && x.Region == m.Region {
			s.Variants = t.Variants
			return s
		}
	}
	return m
}

// Home returns the likely region of a language.
func Home(lang string) string {
	if t, ok := (Tag{Lang: lang}).Maximize(); ok {
		return t.Region
	}
	return ""
}

// Canonical replaces the parts of a tag that have a newer name, as ICU's
// AliasReplacer does.
func (t Tag) Canonical() Tag {
	t.Variants = slices.Clone(t.Variants)
	for range 5 {
		if !t.language(true, true) && !t.language(true, false) && !t.language(false, true) && !t.language(false, false) && !t.und() && !t.others() {
			break
		}
		slices.Sort(t.Variants)
	}
	return t
}

func (t *Tag) language(region, variant bool) bool {
	if region && t.Region == "" {
		return false
	}
	key := t.Lang
	if region {
		key += "_" + t.Region
	}
	if !variant {
		return t.replace(key, region, -1)
	}
	for i, v := range t.Variants {
		if t.replace(key+"_"+v, region, i) {
			return true
		}
	}
	return false
}

func (t *Tag) und() bool {
	for i, v := range t.Variants {
		for j := i + 1; j < len(t.Variants); j++ {
			if n := *t; n.replace("und_"+v+"_"+t.Variants[j], false, i) {
				n.Variants = slices.DeleteFunc(n.Variants, func(x string) bool { return x == t.Variants[j] })
				*t = n
				return true
			}
		}
		if t.replace("und_"+v, false, i) {
			return true
		}
	}
	return false
}

// replace puts in the replacement of an alias; what the alias names goes.
func (t *Tag) replace(key string, region bool, variant int) bool {
	to := load().aliases["language"][key]
	if to == "" {
		return false
	}
	p := strings.Split(to, "_")
	n := Tag{Lang: p[0], Script: t.Script, Region: t.Region, Variants: slices.Clone(t.Variants)}
	if n.Lang == "und" {
		n.Lang = t.Lang
	}
	if region {
		n.Region = ""
	}
	if variant >= 0 {
		n.Variants = slices.Delete(n.Variants, variant, variant+1)
	}
	for _, s := range p[1:] {
		switch {
		case len(s) == 4 && s[0] > '9':
			if n.Script == "" {
				n.Script = s
			}
		case len(s) <= 3:
			if n.Region == "" {
				n.Region = s
			}
		case !slices.Contains(n.Variants, s):
			n.Variants = append(n.Variants, s)
		}
	}
	if n.Lang == t.Lang && n.Script == t.Script && n.Region == t.Region && slices.Equal(n.Variants, t.Variants) {
		return false
	}
	*t = n
	return true
}

func (t *Tag) others() bool {
	a := load().aliases
	if to := a["territory"][t.Region]; to != "" {
		l := strings.Split(to, ",")
		r := l[0]
		if len(l) > 1 {
			if x, _ := (Tag{Lang: t.Lang, Script: t.Script}).Maximize(); slices.Contains(l, x.Region) {
				r = x.Region
			}
		}
		t.Region = r
		return true
	}
	if to := a["script"][t.Script]; to != "" {
		t.Script = to
		return true
	}
	for i, v := range t.Variants {
		if to := a["variant"][v]; to != "" && to != v {
			t.Variants[i] = to
			slices.Sort(t.Variants)
			t.Variants = slices.Compact(t.Variants)
			return true
		}
	}
	return false
}

// Subdivision returns the current name of a region's part, for the keywords
// rg and sd.
func Subdivision(s string) string {
	to, _, _ := strings.Cut(load().aliases["subdivision"][s], ",")
	if to == "" {
		return s
	}
	if len(to) == 2 {
		to += "zzzz"
	}
	return strings.ToLower(to)
}

// Type returns the current name of the type of a Unicode extension keyword:
// level1 for primary of the key ks.
func Type(key, s string) string {
	if to := load().types[key+":"+s]; to != "" {
		return to
	}
	return s
}

// Zone returns the name of a time zone as it is written, and the name ICU
// uses for it: Asia/Kolkata is Asia/Calcutta. It returns "" if there is no
// such zone.
func Zone(s string) (name, id string) {
	name, id, ok := strings.Cut(load().zones[strings.ToLower(s)], "=")
	if !ok {
		id = name
	}
	return name, id
}

// Zones returns the time zones that are not another name of one.
func Zones() []string {
	var l []string
	for _, v := range load().zones {
		if !strings.Contains(v, "=") {
			l = append(l, v)
		}
	}
	return l
}
