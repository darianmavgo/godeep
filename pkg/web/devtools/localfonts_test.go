package devtools

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Disable local fonts, in Rendering: from the next load a font rule finds no installed
// font. What is wanted before that is what Chromium 162 told of the same page.
func TestLocalFontsSwitch(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the page is made for the fonts of Windows")
	}
	const page = `<!doctype html><style>
@font-face { font-family: A; src: local("Georgia Bold"), local(Georgia) }
@font-face { font-family: B; src: local("No Such Font"), local('Verdana') }
@font-face { font-family: C; src: local(CourierNewPSMT) }
@font-face { font-family: D; src: local("Verdana Fett") }
p { font: 20px serif } #a { font-family: A } #b { font-family: B, serif } #c { font-family: C } #d { font-family: D, Arial }
</style><p id=a>one<p id=b>two<p id=c>three<p id=d>four`
	at := site(t, map[string]string{"/": page})
	o := newOwn(t, at+"/")
	fonts := func() string {
		o.do("DOM.enable", "")
		o.do("CSS.enable", "")
		o.do("DOM.getDocument", `{"depth":-1}`)
		var out []string
		for _, id := range []string{"a", "b", "c", "d"} {
			o.settle(100 * time.Millisecond)
			o.b.page.LayoutBox(800, nil)
			o.settle(100 * time.Millisecond)
			n := o.b.page.Doc.ByID(id)
			for _, l := range o.do("CSS.getPlatformFontsForNode", fmt.Sprintf(`{"nodeId":%d}`, o.s.Nodes().Known(n))) {
				if _, name, ok := strings.Cut(l, `"postScriptName":"`); ok {
					name, _, _ = strings.Cut(name, `"`)
					if strings.Contains(l, `"isCustomFont":true`) {
						name += " (of the page)"
					}
					out = append(out, name)
				}
			}
		}
		return strings.Join(out, " ")
	}
	if got, want := fonts(), "Georgia-Bold Verdana CourierNewPSMT Verdana-Bold"; got != want {
		t.Errorf("fonts %s, not %s", got, want)
	}
	o.do("CSS.setLocalFontsEnabled", `{"enabled":false}`)
	o.do("Runtime.evaluate", `{"expression":"{ const s = document.querySelector('style'), t = s.textContent; s.textContent = ''; s.textContent = t }"}`)
	if got, want := fonts(), "TimesNewRomanPSMT TimesNewRomanPSMT TimesNewRomanPSMT ArialMT"; got != want {
		t.Errorf("without local fonts, once the sheet is another, %s, not %s", got, want)
	}
	o.do("CSS.setLocalFontsEnabled", `{"enabled":true}`)
	o.do("CSS.setLocalFontsEnabled", `{"enabled":false}`)
	o.do("Page.navigate", `{"url":"`+at+`/?2"}`)
	o.settle(100 * time.Millisecond)
	if got, want := fonts(), "TimesNewRomanPSMT TimesNewRomanPSMT TimesNewRomanPSMT ArialMT"; got != want {
		t.Errorf("without local fonts %s, not %s", got, want)
	}
}
