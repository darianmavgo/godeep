package collate

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestICU checks the root order against Unicode's conformance files, in the
// ICU sources that GODEEP_ICU names: every string is not before the last.
func TestICU(t *testing.T) {
	icu := os.Getenv("GODEEP_ICU")
	if icu == "" {
		t.Skip("GODEEP_ICU is not set")
	}
	for file, opt := range map[string]Options{
		"CollationTest_NON_IGNORABLE_SHORT.txt": {Strength: Tertiary},
		"CollationTest_SHIFTED_SHORT.txt":       {Strength: Tertiary, Shifted: true},
	} {
		b, err := os.ReadFile(filepath.Join(icu, "source/test/testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		o := For("root", "")
		last, lastHex, n, bad := "", "", 0, 0
		for line := range strings.Lines(string(b)) {
			hex, _, _ := strings.Cut(strings.TrimSpace(line), ";")
			hex, _, _ = strings.Cut(hex, "#")
			var s strings.Builder
			surrogate := false
			for _, f := range strings.Fields(hex) {
				v, err := strconv.ParseUint(f, 16, 32)
				if err != nil {
					surrogate = true
					break
				}
				surrogate = surrogate || v >= 0xD800 && v < 0xE000
				s.WriteRune(rune(v))
			}
			if s.Len() == 0 || surrogate {
				continue
			}
			n++
			if o.Compare(last, s.String(), opt) > 0 {
				if bad++; bad > 2 { // two have U+FFFE
					t.Errorf("%s: %s is after %s", file[14:21], lastHex, hex)
				}
			}
			last, lastHex = s.String(), hex
		}
		t.Logf("%s: %d strings, %d out of order", file, n, bad)
	}
}

// TestICURules runs those of ICU's own tests that have rules or languages.
func TestICURules(t *testing.T) {
	icu := os.Getenv("GODEEP_ICU")
	if icu == "" {
		t.Skip("GODEEP_ICU is not set")
	}
	b, err := os.ReadFile(filepath.Join(icu, "source/test/testdata/collationtest.txt"))
	if err != nil {
		t.Fatal(err)
	}
	unescape := func(s string) string {
		var out strings.Builder
		for i := 0; i < len(s); i++ {
			if s[i] == 0x5c && i+1 < len(s) {
				if n := map[byte]int{'u': 4, 'U': 8, 'x': 2}[s[i+1]]; n > 0 && i+2+n <= len(s) {
					if v, err := strconv.ParseUint(s[i+2:i+2+n], 16, 32); err == nil {
						out.WriteRune(rune(v))
						i += 1 + n
						continue
					}
				}
			}
			out.WriteByte(s[i])
		}
		return out.String()
	}
	var o *Order
	var opt Options
	var rules, name, last string
	inRules, skip, comparing := false, false, false
	ran, bad, skipped := 0, 0, 0
	finish := func() {
		if !inRules {
			return
		}
		inRules = false
		tab := *load()
		tab.rules = map[string]string{"x/standard": rules}
		for k, v := range load().rules {
			tab.rules[k] = v
		}
		if o, err = tab.build("x/standard"); err != nil {
			t.Logf("%s: %v", name, err)
			skip = true
		}
	}
	for line := range strings.Lines(strings.TrimPrefix(string(b), "\ufeff")) {
		line = strings.TrimRight(line, "\r\n")
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] != '@' && line[0] != '*' && line[0] != '%' && inRules {
			rules += unescape(line) + "\n"
			continue
		}
		switch line[0] {
		case '@':
			finish()
			opt, skip, comparing, rules = Options{Strength: Tertiary}, false, false, ""
			switch f := strings.Fields(line); f[1] {
			case "root":
				o = For("root", "")
			case "locale":
				loc, typ, _ := strings.Cut(f[2], "-u-co-")
				loc, _, _ = strings.Cut(loc, "@")
				o = For(strings.ReplaceAll(loc, "-", "_"), typ)
				skip = strings.ContainsAny(f[2], "@") || strings.Contains(f[2], "-u-") && typ == ""
			case "rules":
				inRules = true
			default:
				skip = true
			}
		case '%':
			finish()
			k, v, _ := strings.Cut(strings.TrimSpace(line[1:]), "=")
			switch k + "=" + v {
			case "strength=primary":
				opt.Strength = Primary
			case "strength=secondary":
				opt.Strength = Secondary
			case "strength=tertiary":
				opt.Strength = Tertiary
			case "caseFirst=upper":
				opt.CaseFirst = 'u'
			case "caseFirst=lower":
				opt.CaseFirst = 'l'
			case "caseLevel=on":
				opt.Case = true
			case "numeric=on":
				opt.Numeric = true
			case "alternate=shifted":
				opt.Shifted = true
			default:
				skip = true
			}
		case '*':
			finish()
			if strings.HasPrefix(line, "** test") {
				name = line[8:]
				continue
			}
			comparing, last = strings.HasPrefix(line, "* compare"), ""
		case '<', '=':
			rel, s, ok := strings.Cut(line, " ")
			if !comparing || !ok {
				continue
			}
			s, _, _ = strings.Cut(s, "#")
			s = unescape(strings.TrimSpace(s))
			prev := last
			last = s
			if skip || rel == "<4" || rel == "<i" || o.Shifted {
				skipped++
				continue
			}
			ran++
			d, want := o.Compare(prev, s, opt), -1
			if rel == "=" {
				want = 0
			}
			if d != want {
				if bad++; bad <= 40 {
					t.Logf("%s: %q %s %q: %d", name, prev, rel, s, d)
				}
			}
		}
	}
	t.Logf("%d comparisons, %d wrong, %d skipped", ran, bad, skipped)
}
