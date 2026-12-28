package devtools

import (
	"slices"
	"strings"
	"testing"
)

// The frontend forgets what has ended when it hears of a page, so that comes first.
func TestEndsComeAfterThePage(t *testing.T) {
	at := site(t, map[string]string{"/": `<!doctype html><link rel=stylesheet href=a.css><iframe src=/in></iframe><script src=a.js></script>`, "/a.js": `1`, "/a.css": `p { color: red }`,
		"/in": `<!doctype html><link rel=stylesheet href=b.css><script src=b.js></script>`, "/b.js": `2`, "/b.css": `p { color: red }`})
	b := newTab(t, at+"/")
	c := connect(t, b)
	c.ask("Page.enable", `{}`)
	c.ask("Network.enable", `{}`)
	b.shown = c.s.Shows
	b.Navigate(at + "/")
	b.tick()
	_, events := c.ask("Runtime.evaluate", `{"expression":"1"}`)
	named := map[string]string{}
	var order []string
	for _, line := range strings.Split(events, "\n") {
		id := func(name string) string {
			_, rest, _ := strings.Cut(line[max(0, strings.Index(line, `"request":`)):], `"`+name+`":"`)
			id, _, _ := strings.Cut(rest, `"`)
			return id
		}
		switch method, _, _ := strings.Cut(line, " "); method {
		case "Network.requestWillBeSent":
			named[id("requestId")] = strings.TrimPrefix(id("url"), at)
		case "Network.loadingFinished":
			order = append(order, named[id("requestId")])
		case "Page.frameNavigated":
			order = append(order, "shows "+strings.TrimPrefix(id("url"), at))
		}
	}
	for _, l := range [][]string{{"/", "/a.js", "/a.css"}, {"/in", "/b.js", "/b.css"}} {
		page := slices.Index(order, "shows "+l[0])
		for i, name := range l {
			if at := slices.Index(order, name); at < 0 || page < 0 || i > 0 && at < page {
				t.Errorf("%s: %q", name, order)
			}
		}
	}
}
