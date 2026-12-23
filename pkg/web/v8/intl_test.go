package v8

import (
	"context"
	"testing"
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
