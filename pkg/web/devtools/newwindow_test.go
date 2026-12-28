package devtools

import (
	"strings"
	"testing"

	"godeep/pkg/web/content"
)

// What Chromium's own test frame-requested-navigation-disposition.js expects, and
// window-open.js of window.open.
func TestLinksElsewhere(t *testing.T) {
	addr := site(t, map[string]string{"/": `<style>body{margin:0}</style><a href="/next">Click me</a>`, "/next": `next`})
	b := newTab(t, "")
	windows := content.NewWindows(func() {})
	b.window = windows.New()
	b.Navigate(addr + "/")
	c := connect(t, b)
	c.ask("Page.enable", `{}`)
	windows.Take()
	for _, how := range []struct{ button, held, where string }{{"left", "8", "newWindow"}, {"left", "2", "newTab"}, {"middle", "0", "newTab"}} {
		events := ""
		for _, typ := range []string{"mousePressed", "mouseReleased"} {
			_, e := c.ask("Input.dispatchMouseEvent", `{"type":"`+typ+`","button":"`+how.button+`","clickCount":1,"x":5,"y":5,"modifiers":`+how.held+`}`)
			events += e
		}
		if strings.Count(events, "frameRequestedNavigation") != 1 || !strings.Contains(events, `"disposition":"`+how.where+`"`) || !strings.Contains(events, addr+"/next") {
			t.Errorf("%v: %s", how, events)
		}
		if b.page.URL != addr+"/" {
			t.Fatalf("%v: the tab went to %s", how, b.page.URL)
		}
		if l := windows.Take(); len(l) != 1 || l[0].Do != content.WindowOpen || l[0].URL != addr+"/next" {
			t.Errorf("%v: asked for %+v", how, l)
		}
	}
	_, events := c.ask("Runtime.evaluate", `{"expression":"window.open('path.html', 'mine', 'width=300,noopener'); 0","userGesture":true}`)
	if want := `Page.windowOpen {"url":"` + addr + `/path.html","userGesture":true,"windowFeatures":["width=300","resizable","noopener"],"windowName":"mine"}`; !strings.Contains(events, want) {
		t.Errorf("window.open: %s\nwant %s", events, want)
	}
	c.ask("Input.dispatchMouseEvent", `{"type":"mousePressed","button":"left","clickCount":1,"x":5,"y":5}`)
	_, events = c.ask("Input.dispatchMouseEvent", `{"type":"mouseReleased","button":"left","clickCount":1,"x":5,"y":5}`)
	scheduled, requested := strings.Index(events, "Page.frameScheduledNavigation"), strings.Index(events, `"disposition":"currentTab"`)
	if scheduled < 0 || requested < scheduled || b.page.URL != addr+"/next" {
		t.Errorf("a click: at %s after %s", b.page.URL, events)
	}
}
