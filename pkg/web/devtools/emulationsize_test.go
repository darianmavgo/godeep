package devtools

import (
	"strings"
	"testing"
)

// TestEmulatedPages has what pages without a viewport tag, and with one, make of a telephone or a
// tablet, as Chromium 162 has it.
func TestEmulatedPages(t *testing.T) {
	at := site(t, map[string]string{"/": "<title>empty</title>", "/none": "<!DOCTYPE html><script></script><p>x", "/own": "<!DOCTYPE html><meta name=viewport content='width=device-width'><script></script><p>x",
		"/early": "<!DOCTYPE html><script>document.write('<meta name=viewport content=width=320>')</script><script>window.early = innerWidth + ' ' + document.documentElement.clientWidth + ' ' + matchMedia('(width: 320px)').matches</script><p>x"})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	for _, x := range [][3]string{
		{"1200", "/none", "1200,0"}, // no less than the screen is wide
		{"320", "/none", "980,0"},
		{"1200", "/own", "1200,0"},
		{"320", "/own", "320,0"},
	} {
		c.must("Emulation.setDeviceMetricsOverride", `{"width":`+x[0]+`,"height":1000,"deviceScaleFactor":1,"mobile":true}`)
		c.ask("Page.navigate", `{"url":"`+at+x[1]+`"}`)
		b.show()
		if s := c.asked(`document.documentElement.clientWidth + "," + window.orientation`); !strings.Contains(s, `"`+x[2]+`"`) {
			t.Errorf("%s in %s: %s, want %s", x[1], x[0], s, x[2])
		}
	}
	// A script right after the tag knows of it, before anything is shown.
	c.must("Emulation.setDeviceMetricsOverride", `{"width":1200,"height":1000,"deviceScaleFactor":2,"mobile":true}`)
	c.ask("Page.navigate", `{"url":"`+at+`/early"}`)
	c.evals(`early`, "321 320 true") // 321 as in Chromium, for its floats
	c.must("Emulation.clearDeviceMetricsOverride", "{}")
	c.ask("Page.navigate", `{"url":"`+at+`/own"}`)
	if s := c.asked(`"orientation" in window`); !strings.Contains(s, "false") {
		t.Error(s)
	}
}
