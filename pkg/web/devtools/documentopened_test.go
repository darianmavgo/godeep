package devtools

import (
	"strings"
	"testing"
)

// As Chromium's own iframe-srcdoc-write.js and iframe-srcdoc-write-delay.js expect: a
// document that is written has the address of the page whose script opened it.
func TestDocumentOpened(t *testing.T) {
	addr := site(t, map[string]string{
		"/": `<iframe srcdoc id="empty"></iframe><script>
			const d = document.getElementById("empty").contentDocument; d.open(); d.write("<h1>Hello</h1>"); d.close();
			</script><iframe srcdoc="<p>there" id="full"></iframe>`,
	})
	b := newTab(t, "")
	c := connect(t, b)
	b.shown = c.s.Shows
	c.ask("Page.enable", `{}`)
	b.Navigate(addr + "/")
	_, events := c.ask("Page.getNavigationHistory", `{}`)
	opened := func(events string) (l []string) {
		for _, e := range strings.Split(events, "\n") {
			if strings.HasPrefix(e, "Page.documentOpened ") {
				l = append(l, e)
			}
		}
		return l
	}
	if l := opened(events); len(l) != 1 || !strings.Contains(l[0], `"url":"`+addr+`/"`) {
		t.Errorf("in an empty frame: %q", l)
	}
	_, events = c.ask("Runtime.evaluate", `{"expression":"{ const d = document.getElementById('full').contentDocument; d.open(); d.write('x'); d.close(); }"}`)
	if l := opened(events); len(l) != 1 || !strings.Contains(l[0], `"url":"`+addr+`/"`) {
		t.Errorf("in one with a page: %q", l)
	}
}
