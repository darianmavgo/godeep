package v8

import (
	"context"
	"testing"
)

func TestBase64ReadAndLocaleVariants(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	ctx := context.Background()
	cases := [][2]string{
		{`(() => { const r = new Uint8Array(3).setFromBase64("QUJD "); return r.read + "," + r.written; })()`, "5,3"},
		{`(() => { const r = new Uint8Array(3).setFromBase64("QUJD    QUJD"); return r.read + "," + r.written; })()`, "4,3"},
		{`(() => { try { new Uint8Array(3).setFromBase64("QUJD####"); return "no"; } catch (e) { return e.name; } })()`, "SyntaxError"},
		{`(() => { try { new Uint8Array(3).setFromBase64("QUJDQ"); return "no"; } catch (e) { return e.name; } })()`, "SyntaxError"},
		{`(() => { try { Uint8Array.fromBase64("QUJD\u2020"); return "no"; } catch (e) { return e.name; } })()`, "SyntaxError"},
		{`(() => { try { new Intl.Locale("en", {variants: "heploc-alalc97-baku1926-luna1918-colb1945-petr17-aaland-saaho-posix-oxendict-pinyin-fonipa-1990-1901-1606pcm-1959-1994-1996-16102-16103-aluku-ao1990-aragon-arkadj-asyrc-balanka-barla"}); return "no"; } catch (e) { return e.name; } })()`, "RangeError"},
	}
	for _, c := range cases {
		v, err := iso.Eval(ctx, c[0])
		if err != nil || v.ToString() != c[1] {
			t.Errorf("%s = %q (%v), want %q", c[0], v.ToString(), err, c[1])
		}
	}
}
