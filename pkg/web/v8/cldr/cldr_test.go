package cldr

import "testing"

func TestPatterns(t *testing.T) {
	for _, c := range [][3]string{
		{"en-US", "yMd", "M/d/y"}, {"en-US", "yMMMd", "MMM d, y"}, {"en-US", "yMMMMEEEEd", "EEEE, MMMM d, y"}, {"en-US", "yMdhms", "M/d/y, h:mm:ss\u202fa"},
		{"en-US", "MMMMdh", "MMMM d 'at' h\u202fa"}, {"en-US", "yyMMdd", "MM/dd/yy"}, {"en-US", "hmmsssS", "h:mm:ss.S\u202fa"},
		{"en-GB", "yMd", "dd/MM/y"}, {"en-GB", "yMMMdHm", "d MMM y, HH:mm"}, {"de-DE", "yMd", "d.M.y"}, {"de", "yMMMMEEEEd", "EEEE, d. MMMM y"},
		{"de-AT", "yMMMMd", "d. MMMM y"}, {"fr-FR", "yMd", "dd/MM/y"}, {"ja-JP", "yMMMMd", "y年M月d日"}, {"ko", "yMMMMEEEEd", "y년 MMMM d일 EEEE"},
		{"es-ES", "yMMMMd", "d' de 'MMMM' de 'y"}, {"zh-TW", "yMd", "y/M/d"}, {"sv", "yMd", "y-MM-dd"}, {"ru", "yMMMM", "LLLL y\u202fг."},
		{"en-US", "hmmz", "h:mm\u202fa z"}, {"en-US", "yMdv", "M/d/y, v"}, {"pt-BR", "MMMd", "d' de 'MMM"},
	} {
		l := Find(c[0])
		if l == nil {
			t.Fatalf("no %s", c[0])
		}
		if got := l.Pattern(c[1], 'h', "."); got != c[2] {
			t.Errorf("%s %s = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestPlural(t *testing.T) {
	for _, c := range []struct {
		loc, i, f string
		exp       int
		ord       bool
		want      string
	}{
		{"en", "1", "", 0, false, "one"}, {"en", "1", "0", 0, false, "other"}, {"en", "22", "", 0, true, "two"}, {"en", "12", "", 0, true, "other"},
		{"ru", "1", "", 0, false, "one"}, {"ru", "3", "", 0, false, "few"}, {"ru", "11", "", 0, false, "many"}, {"ru", "1", "5", 0, false, "other"},
		{"ar", "0", "", 0, false, "zero"}, {"ar", "2", "", 0, false, "two"}, {"ar", "105", "", 0, false, "few"}, {"pl", "5", "", 0, false, "many"},
		{"fr", "1", "5", 0, false, "one"}, {"fr", "1000000", "", 0, false, "many"}, {"fr", "1", "", 6, false, "many"}, {"ja", "1", "", 0, false, "other"},
	} {
		if got := Find(c.loc).Plural(c.i, c.f, c.exp, c.ord); got != c.want {
			t.Errorf("%s %s.%s: %s, want %s", c.loc, c.i, c.f, got, c.want)
		}
	}
}

func TestFind(t *testing.T) {
	for tag, want := range map[string]string{"zh-TW": "zh_Hant_TW", "zh-HK": "zh_Hant_HK", "de-XX": "de", "no": "no", "sr-RS": "sr_Cyrl_RS", "pt-BR": "pt_BR", "en-US": "en_US"} {
		if l := Find(tag); l == nil || l.Name != want {
			t.Errorf("%s: %+v, want %s", tag, l, want)
		}
	}
	if Find("xx") != nil {
		t.Error("xx has data")
	}
	de := Find("de-DE")
	if g := de.Get(Core, "n/latn/symbols/group") + de.Get(Names, "l/en") + de.Get(Units, "l/meter/one"); g != ".Englisch{0} Meter" {
		t.Error(g)
	}
}
