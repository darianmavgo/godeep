package v8

import (
	"context"
	"testing"

	"godeep/pkg/web/v8/cldr"
)

// The values are those of V8's test/intl suite and ECMA-402's rules.
func TestIntlNumberRules(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	if _, err := iso.Eval(context.Background(), `
		var nf = (o, v) => new Intl.NumberFormat("en", o).format(v);
		var err = f => { try { return f() } catch (e) { return e.name } };
	`); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{
		{`nf({style: "currency", currency: "USD", notation: "scientific"}, 1234.5)`, "$1.235E3"},
		{`nf({notation: "compact", minimumFractionDigits: 1}, 1234.5678)`, "1.235K"},
		{`nf({notation: "compact"}, 999999)`, "1M"},
		{`nf({notation: "engineering"}, 999999.9)`, "1E6"},
		{`nf({style: "currency", currency: "USD", roundingIncrement: 5}, 1.23)`, "$1.25"},
		{`nf({roundingIncrement: 25, maximumFractionDigits: 2, minimumFractionDigits: 2}, -1.13)`, "-1.25"},
		{`nf({}, "0xffffffffffffffffff")`, "4,722,366,482,869,645,213,695"},
		{`err(() => nf({roundingIncrement: 5, maximumFractionDigits: 2, minimumFractionDigits: 0}, 1))`, "RangeError"},
		{`err(() => nf({roundingIncrement: 5, maximumSignificantDigits: 2}, 1))`, "TypeError"},
		{`new Intl.PluralRules("fr", {notation: "scientific"}).select(1e6)`, "many"},
		{`new Intl.PluralRules("ar").resolvedOptions().pluralCategories.join()`, "zero,one,two,few,many,other"},
		{`new Date(Date.UTC(-3760, 8, 7)).toUTCString()`, "Mon, 07 Sep -3760 00:00:00 GMT"},
	} {
		v, err := iso.Eval(context.Background(), c[0])
		if err != nil || v.ToString() != c[1] {
			t.Errorf("%s = %q (%v), want %q", c[0], v.ToString(), err, c[1])
		}
	}
}

func TestIntlTagsAndOptions(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	if _, err := iso.Eval(context.Background(), `
		var canon = l => Intl.getCanonicalLocales(l)[0];
		var most = l => String(new Intl.Locale(l).maximize());
		var least = l => String(new Intl.Locale(l).minimize());
		var zone = timeZone => new Intl.DateTimeFormat("en", {timeZone}).resolvedOptions().timeZone;
		var err = f => { try { return f() } catch (e) { return e.name + ": " + e.message } };
	`); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{
		{`["scc", "cnr", "sgn-de-u-co-phonebk", "cel-gaulish", "ru-SU", "hy-SU", "fr-ZR", "no"].map(canon).join()`, "sr,sr-ME,gsg-u-co-phonebk,xtg,ru-RU,hy-AM,fr-CD,no"},
		{`["zh-TW", "und", "sr-ME", "az-IR", "en-Shaw", "xx"].map(most).join()`, "zh-Hant-TW,en-Latn-US,sr-Latn-ME,az-Arab-IR,en-Shaw-GB,xx"},
		{`["zh-Hant-TW", "zh-Hans-CN", "en-Latn-US", "es-Latn-419"].map(least).join()`, "zh-TW,zh,en,es-419"},
		{`["etc/zulu", "GMT", "euRope/beLGRade", "Asia/Kolkata", "etc/gmt-9", "antarctica/dumontdurville"].map(zone).join()`, "UTC,UTC,Europe/Belgrade,Asia/Calcutta,Etc/GMT-9,Antarctica/DumontDUrville"},
		{`err(() => zone("PST"))`, "RangeError: Invalid time zone specified: PST"},
		{`err(() => new Intl.NumberFormat("en", {numberingSystem: ""}))`, "RangeError: Invalid numberingSystem : "},
		{`err(() => new Intl.DateTimeFormat("en", {dateStyle: "long", day: "numeric"}))`, "TypeError: Invalid option : option"},
		{`err(() => (1).toLocaleString("en", {style: "unit", unit: "son"}))`, "RangeError: Invalid unit argument for Number.prototype.toLocaleString() 'son'"},
		{`{ let i = Object.create(Intl.NumberFormat.prototype); (Intl.NumberFormat.call(i) === i) + i.format(1234) }`, "true1,234"},
		{`"abCß i".toLocaleUpperCase("tr") + "aBcI\u0307 I".toLocaleLowerCase("tr")`, "ABCSS İabci ı"},
	} {
		v, err := iso.Eval(context.Background(), c[0])
		if err != nil || v.ToString() != c[1] {
			t.Errorf("%s = %q (%v), want %q", c[0], v.ToString(), err, c[1])
		}
	}
	for _, z := range cldr.Zones() {
		if x, _ := loadZone(z); x == nil {
			t.Errorf("no time zone %s", z)
		}
	}
}
