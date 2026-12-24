package content

import (
	"os"
	"strings"
	"testing"
)

// The features of a font that CSS asks for: widths and computed values are
// Chrome's, with fonts that Windows has.
func TestFontFeatures(t *testing.T) {
	for _, f := range []string{"calibri.ttf", "constan.ttf", "segoeui.ttf"} {
		if _, err := os.Stat(`C:\Windows\Fonts\` + f); err != nil {
			t.Skip("needs the fonts of Windows")
		}
	}
	page, want := []string{`<!doctype html><meta charset=utf-8><style>body{margin:0;font:40px/50px Calibri}s{text-decoration:none;white-space:pre}</style><body>`}, [][2]string{}
	for _, c := range [][2]string{
		{"", "709.92"}, {"font-feature-settings:'tnum'", "709.92"}, {"font-feature-settings:'pnum'", "665.24"},
		{"font-feature-settings:'onum'", "709.92"}, {"font-feature-settings:'liga' 0", "712.01"},
		{"font-feature-settings:'liga'", "709.92"}, {"font-feature-settings:'kern' 0", "720.23"},
		{"font-feature-settings:'kern' off,'liga' off", "722.7"}, {"font-feature-settings:'smcp'", "738.56"},
		{"font-feature-settings:'zzzz'", "709.92"}, {"font-variant-numeric:oldstyle-nums proportional-nums", "664.79"},
		{"font-variant-ligatures:none", "712.01"}, {"font-variant-ligatures:no-common-ligatures", "712.01"},
		{"font-variant:small-caps tabular-nums", "738.56"}, {"letter-spacing:2px;font-feature-settings:'liga'", "787.92"},
		{"letter-spacing:2px", "798.01"}, {"font-variant-numeric:diagonal-fractions", "539.51"},
		{"font-family:Constantia", "688.09"}, {"font-family:Constantia;font-feature-settings:'lnum'", "705.31"},
		{"font-family:Constantia;font-variant-numeric:lining-nums tabular-nums", "774.69"},
		{"font-family:Segoe UI;font-feature-settings:'ss01','case'", "770.44"},
	} {
		page = append(page, `<s style="`+c[0]+`">office 1/2 0123456789 VAT 11111 ft fi AV To</s><br>`)
		want = append(want, [2]string{`(() => { const w = document.querySelector("s[style=\"` + c[0] + `\"]").getBoundingClientRect().width; return Math.abs(w - ` + c[1] + `) < 0.1 ? "` + c[1] + `" : String(w); })()`, c[1]})
	}
	for _, c := range [][3]string{
		{`font-feature-settings:'cv02' 1, \"tnum\" on,'liga' off,'aalt' 3`, "fontFeatureSettings", `"aalt" 3, "cv02", "liga" 0, "tnum"`},
		{"font-feature-settings:'cv02' 1;font-feature-settings:'abc'", "fontFeatureSettings", `"cv02"`},
		{"font-variant-numeric:tabular-nums lining-nums", "fontVariantNumeric", "lining-nums tabular-nums"},
		{"font-variant-numeric:tabular-nums proportional-nums", "fontVariantNumeric", "normal"},
		{"font-variant:small-caps tabular-nums no-contextual", "fontVariant", "no-contextual small-caps tabular-nums"},
		{"font-variant:none", "fontVariantLigatures", "none"}, {"font-variant:none", "fontVariant", "none"},
		{"font-variant:tabular-nums;font:10px Arial", "fontVariantNumeric", "normal"},
		{"font:small-caps 10px Arial", "fontVariantCaps", "small-caps"},
		{"-webkit-font-feature-settings:'tnum'", "fontFeatureSettings", `"tnum"`},
		{"font-feature-settings:'tnum';font:inherit", "fontFeatureSettings", "normal"},
		{"", "fontVariantLigatures", "normal"},
	} {
		want = append(want, [2]string{`(() => { const e = document.createElement("p"); e.style.cssText = "` + c[0] + `"; document.body.append(e); const v = getComputedStyle(e).` + c[1] + `; e.remove(); return v; })()`, c[2]})
	}
	evals(t, loadHTML(t, strings.Join(page, "")), want)
}
