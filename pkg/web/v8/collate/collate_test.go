package collate

import (
	"slices"
	"strings"
	"testing"
)

// TestRules builds the order of every language.
func TestRules(t *testing.T) {
	tab := load()
	for name := range tab.rules {
		if i := strings.IndexByte(name, '/'); slices.Contains([]string{"alias", "default", "parent"}, name[i+1:]) {
			continue
		}
		if _, err := tab.build(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOrder(t *testing.T) {
	for _, c := range []struct {
		loc, typ, want string
		opt            Options
	}{
		{"en", "", "_ - , 1 10 2 a A á ab b résumé Résumé resume2 z α б 中", Options{Strength: Tertiary}},
		{"en", "", "co-op CO-OP cop", Options{Strength: Tertiary, Shifted: true}},
		{"en", "", "a1 a2 a02b a10 a100 b1", Options{Strength: Tertiary, Numeric: true}},
		{"de", "", "Ä AE Ärger Az", Options{Strength: Tertiary}},
		{"de", "phonebk", "AE Ä Af", Options{Strength: Tertiary}},
		{"de", "", "fluße Fluße flüsse FUSSE Fuße März", Options{Strength: Tertiary}},
		{"sv", "", "a z å ä ö", Options{Strength: Tertiary}},
		{"da", "", "A a Z z Æ æ Ø ø Å å aa", Options{Strength: Tertiary}},
		{"es", "", "n nz ñ o", Options{Strength: Tertiary}},
		{"es", "trad", "cz ch d lz ll m", Options{Strength: Tertiary}},
		{"cs", "", "c cz č d h ch i", Options{Strength: Tertiary}},
		{"hr", "", "c č ć d dž đ l lj m", Options{Strength: Tertiary}},
		{"lt", "", "i y j", Options{Strength: Tertiary}},
		{"et", "", "s š z ž t õ ä ö ü", Options{Strength: Tertiary}},
		{"tr", "", "c ç g ğ h ı i j", Options{Strength: Tertiary}},
		{"vi", "", "a à ả ã á ạ ă â b d đ e", Options{Strength: Tertiary}},
		{"sr", "", "алав Андрија жирафа ћук чука џак abc", Options{Strength: Tertiary}},
		{"ru", "", "е ё ж и й к z", Options{Strength: Tertiary}},
		{"zh", "", "阿 八 吃 张 中 a", Options{Strength: Tertiary}},
		{"zh_Hant", "", "一 丁 人 中 a", Options{Strength: Tertiary}},
		{"zh_TW", "", "一 丁 人 中 a", Options{Strength: Tertiary}},
		{"ja", "", "a あ い か が き 亜 愛 一", Options{Strength: Tertiary}},
		{"ko", "", "가 伽 각 나 다", Options{Strength: Tertiary}},
		{"fr", "", "cote coté côte côté", Options{Strength: Tertiary}},
		{"fr_CA", "", "cote côte coté côté", Options{Strength: Tertiary}},
		{"en", "", "A a B b", Options{Strength: Tertiary, CaseFirst: 'u'}},
		{"th", "", "กก กข แก", Options{Strength: Tertiary}},
		{"en", "emoji", "😀 😃 👋 a", Options{Strength: Tertiary}},
	} {
		o := For(c.loc, c.typ)
		l := strings.Fields(c.want)
		for i := range l {
			for j := range i {
				if d, e := o.Compare(l[j], l[i], c.opt), o.Compare(l[i], l[j], c.opt); d != -1 || e != 1 {
					t.Errorf("%s %s: %s, %s: %d %d", c.loc, c.typ, l[j], l[i], d, e)
				}
			}
		}
	}
}

func TestEqual(t *testing.T) {
	o := For("en", "")
	for _, c := range []struct {
		a, b string
		opt  Options
	}{
		{"a", "Á", Options{}},
		{"a", "A", Options{Strength: Secondary}},
		{"a", "á", Options{Case: true}},
		{"", "\x01\u00ad\u0604", Options{Strength: Tertiary}},
		{"", " *", Options{Strength: Tertiary, Shifted: true}},
		{"q\u0307\u0323", "q\u0323\u0307", Options{Strength: Tertiary}},
		{"007", "7", Options{Strength: Tertiary, Numeric: true}},
		{"ä", "a\u0308", Options{Strength: Tertiary}},
	} {
		if d := o.Compare(c.a, c.b, c.opt); d != 0 {
			t.Errorf("%q, %q: %d", c.a, c.b, d)
		}
	}
	if o.Compare("a", "A", Options{Case: true}) == 0 || o.Compare("a", "á", Options{Strength: Secondary}) == 0 {
		t.Error("case or accents don't count")
	}
}

func BenchmarkCompare(b *testing.B) {
	o := For("en", "")
	for b.Loop() {
		o.Compare("hello world one", "hello world two", Options{Strength: Tertiary})
	}
}

func BenchmarkLoadPinyin(b *testing.B) {
	for b.Loop() {
		load().build("zh/pinyin")
	}
}
