package devtools

import (
	"os"
	"strings"
	"testing"
	"time"
)

// What the CSS domain tells of by itself: fonts that come or can't be had, media queries that
// may have changed, and sheets whose file is missing. What is wanted is what Chromium 162 told
// of the same page.
func TestCSSNews(t *testing.T) {
	font, err := os.ReadFile("../raster/roboto/Roboto-Bold.woff2")
	if err != nil {
		t.Fatal(err)
	}
	const page = `<!doctype html><link rel=stylesheet href=/none.css><style>
@font-face { font-family: Good; src: url(/bad.woff2), url(/good.woff2); font-weight: 100 900; font-display: swap; unicode-range: U+0-7F, U+A9 }
@font-face { font-family: Bad; src: url(/bad.woff2) }
#a { font-family: Good } #b { font-family: Bad } @media (max-width: 500px) { p { color: red } }
</style><p id=a>a<p id=b>b`
	at := site(t, map[string]string{"/": page, "/good.woff2": string(font)})
	o := newOwn(t, at+"/")
	laid := func() (l []string) {
		for range 3 {
			o.settle(200 * time.Millisecond)
			l = append(l, o.do("Runtime.evaluate", `{"expression":"document.body.offsetWidth"}`)...)
		}
		return l
	}
	only := func(l []string, event string) (out []string) {
		for _, m := range l {
			if strings.Contains(m, `"method":"`+event+`"`) {
				out = append(out, m)
			}
		}
		return out
	}
	laid()
	o.do("DOM.enable", "")
	l := o.do("CSS.enable", "")
	sheets := only(l, "CSS.styleSheetAdded")
	if len(sheets) != 2 || !strings.Contains(sheets[0], `"loadingFailed":true`) || !strings.Contains(sheets[0], `"length":0`) || !strings.Contains(sheets[0], `"sourceURL":"`+at+`/"`) || strings.Contains(sheets[1], "loadingFailed") {
		t.Errorf("sheets: %q", sheets)
	}
	const good = `"params":{"font":{"fontDisplay":"swap","fontFamily":"Good","fontStretch":"normal","fontStyle":"normal","fontVariant":"normal","fontWeight":"100 900","platformFontFamily":"Roboto","src":"`
	told := func(when string, l []string, nothing int) {
		t.Helper()
		var with, without int
		for _, m := range only(l, "CSS.fontsUpdated") {
			if strings.Contains(m, `"params":{}`) {
				without++
			} else if with++; !strings.Contains(m, good+at+`/good.woff2","unicodeRange":"U+0-7F, U+A9"}`) {
				t.Errorf("%s: %s", when, m)
			}
		}
		if with != 1 || without < nothing {
			t.Errorf("%s: %d fonts and %d without one: %q", when, with, without, l)
		}
	}
	told("at the start", l, 0)

	o.do("Page.enable", "")
	l = o.do("Page.navigate", `{"url":"`+at+`/?2"}`)
	told("in the next page", append(l, laid()...), 2)

	for _, c := range [][2]string{
		{"Emulation.setDeviceMetricsOverride", `{"width":400,"height":600,"deviceScaleFactor":1,"mobile":false}`},
		{"Emulation.setEmulatedMedia", `{"features":[{"name":"prefers-color-scheme","value":"dark"}]}`},
		{"Emulation.setEmulatedMedia", `{"media":"print"}`},
	} {
		if l := only(o.do(c[0], c[1]), "CSS.mediaQueryResultChanged"); len(l) == 0 {
			t.Errorf("%s %s: no media query changed", c[0], c[1])
		}
	}

	o.do("Runtime.evaluate", `{"expression":"var l=document.createElement('link');l.rel='stylesheet';l.href='/gone.css';document.head.append(l)"}`)
	l = only(laid(), "CSS.styleSheetAdded")
	if len(l) != 1 || !strings.Contains(l[0], `"loadingFailed":true`) {
		t.Fatalf("a script's link: %q", l)
	}
	_, id, _ := strings.Cut(l[0], `"styleSheetId":"`)
	id, _, _ = strings.Cut(id, `"`)
	if l := o.do("CSS.getStyleSheetText", `{"styleSheetId":"`+id+`"}`); !strings.Contains(strings.Join(l, ""), `"text":""`) {
		t.Errorf("its text: %q", l)
	}
	o.do("CSS.setStyleSheetText", `{"styleSheetId":"`+id+`","text":"p{color:blue}"}`)
	l = o.do("Runtime.evaluate", `{"expression":"l.remove()"}`)
	if l := only(append(l, laid()...), "CSS.styleSheetRemoved"); len(l) != 1 {
		t.Errorf("without the link: %q", l)
	}
	o.do("CSS.disable", "")
	if l := o.do("Emulation.setEmulatedMedia", `{"media":""}`); len(only(l, "CSS.mediaQueryResultChanged")) > 0 {
		t.Error("told when it's off")
	}
}
