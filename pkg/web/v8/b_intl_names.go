package v8

import (
	"strings"
	"unicode"

	"godeep/pkg/web/v8/cldr"
)

// listText joins the elements of a list the way a language does.
func listText(d *cldr.Locale, typ, style string, l []string) []part {
	key := "l/" + map[string]string{"conjunction": "standard", "disjunction": "or", "unit": "unit"}[typ]
	if style != "long" {
		key += "-" + style
	}
	var out []part
	tail := ""
	for i, s := range l {
		if i > 0 {
			k := "/middle"
			switch {
			case len(l) == 2:
				k = "/2"
			case i == len(l)-1:
				k = "/end"
			case i == 1:
				k = "/start"
			}
			p := d.Get(cldr.Core, key+k)
			if k == "/2" || k == "/end" {
				p = joinWord(d.Name, p, s)
			}
			_, sep, _ := strings.Cut(p, "{0}")
			sep, end, _ := strings.Cut(sep, "{1}")
			if sep != "" {
				out = append(out, part{"literal", sep})
			}
			tail = end + tail
		}
		out = append(out, part{"element", s})
	}
	if tail != "" {
		out = append(out, part{"literal", tail})
	}
	return out
}

// joinWord adapts the word before the last element: Spanish y and o change
// before their own sound, Hebrew has a hyphen before other scripts.
func joinWord(loc, p, next string) string {
	s := strings.ToLower(next)
	switch lang, _, _ := strings.Cut(loc, "_"); lang {
	case "es":
		i, hi := strings.HasPrefix(s, "i"), strings.HasPrefix(s, "hi")
		if i || hi && !strings.HasPrefix(s, "hia") && !strings.HasPrefix(s, "hie") {
			p = strings.Replace(p, "} y {", "} e {", 1)
		}
		if strings.HasPrefix(s, "o") || strings.HasPrefix(s, "ho") || strings.HasPrefix(s, "8") || s == "11" || strings.HasPrefix(s, "11 ") {
			p = strings.Replace(p, "} o {", "} u {", 1)
		}
	case "he":
		for _, r := range next {
			if !unicode.Is(unicode.Hebrew, r) {
				p = strings.Replace(p, "\u05d5{1}", "\u05d5-{1}", 1)
			}
			break
		}
	}
	return p
}

// languageName names a language, "" if it has no name. With dialect the
// region or script can be part of the name: British English.
func languageName(d *cldr.Locale, t localeTag, short, dialect bool) string {
	get := func(k string) string {
		if short {
			if s := d.Get(cldr.Names, "ls/"+k); s != "" {
				return s
			}
		}
		return d.Get(cldr.Names, "l/"+k)
	}
	name, script, region := "", t.script, t.region
	if dialect {
		if script != "" && region != "" {
			if name = get(t.lang + "_" + script + "_" + region); name != "" {
				script, region = "", ""
			}
		}
		if name == "" && script != "" {
			if name = get(t.lang + "_" + script); name != "" {
				script = ""
			}
		}
		if name == "" && region != "" {
			if name = get(t.lang + "_" + region); name != "" {
				region = ""
			}
		}
	}
	if name == "" {
		name = get(t.lang)
	}
	if name == "" {
		return ""
	}
	rest := ""
	add := func(s string) {
		s = strings.NewReplacer("(", "[", ")", "]", "（", "［", "）", "］").Replace(s)
		if rest == "" {
			rest = s
			return
		}
		rest = strings.NewReplacer("{0}", rest, "{1}", s).Replace(d.Get(cldr.Names, "p/separator"))
	}
	named := func(code string, keys ...string) {
		if code == "" {
			return
		}
		for _, k := range keys {
			if s := d.Get(cldr.Names, k+code); s != "" {
				add(s)
				return
			}
		}
		add(code)
	}
	if short {
		named(script, "ss/", "s/")
		named(region, "rs/", "r/")
	} else {
		named(script, "s/")
		named(region, "r/")
	}
	for _, v := range t.variants {
		add(strings.ToUpper(v))
	}
	if rest == "" {
		return name
	}
	return strings.NewReplacer("{0}", name, "{1}", rest).Replace(d.Get(cldr.Names, "p/pattern"))
}
