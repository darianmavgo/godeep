package devtools

import (
	"strings"
	"testing"
	"time"
)

// TestPlayerIconsOnce has two clients listen to a page with a video, as when Lighthouse runs:
// each hears of every picture of its controls once.
func TestPlayerIconsOnce(t *testing.T) {
	at := site(t, map[string]string{"/empty": "<title>empty</title>", "/": `<!doctype html><title>x</title><video controls width=300 height=200></video>`})
	o := newOwn(t, at+"/empty")
	var other []string
	s := NewSession(o.b, func(m []byte) { other = append(other, string(m)) })
	s.Receive([]byte(`{"id":1,"method":"Network.enable"}`))
	o.b.shown = func() { o.s.Shows(); s.Shows() }
	o.do("Network.enable", "{}")
	one := o.do("Page.navigate", `{"url":"`+at+`/"}`)
	o.settle(time.Second)
	for i, l := range [][]string{append(one, o.take()...), other} {
		times := map[string]int{}
		for _, m := range l {
			if _, u, ok := strings.Cut(m, `"url":"data:image/svg+xml`); ok && strings.Contains(m, `"Network.requestWillBeSent"`) {
				u, _, _ = strings.Cut(u, `"`)
				times[u]++
			}
		}
		if len(times) == 0 {
			t.Errorf("client %d hears of none", i)
		}
		for u, n := range times {
			if n != 1 {
				t.Errorf("client %d hears %d times of %.60s", i, n, u)
			}
		}
	}
}
