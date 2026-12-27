package gomiumgio

import (
	"testing"
	"time"
)

// A page that is left by a click on a link is kept too, with what was typed in
// it, with and without scripts.
func TestKeptAfterLink(t *testing.T) {
	for name, more := range map[string]string{
		"plain":  "",
		"script": `<script>addEventListener("pageshow", e => document.title = "a" + e.persisted)</script>`,
		"asks":   `<script>addEventListener("beforeunload", e => { if (t.value) e.preventDefault() })</script>`,
	} {
		t.Run(name, func(t *testing.T) {
			s := newWebSite(t)
			s.page("app.test/", `<title>a</title><p><a id=l href="/two">next</a></p><textarea id=t></textarea>`+more)
			s.page("app.test/two", `<title>b</title><h1>Two</h1>`)
			b := s.open(t, s.profile(), "http://app.test/")
			w := b.win.tab()
			b.wait(5*time.Second, func() bool { return w.web.page != nil && !w.loading })
			b.click("t")
			b.keys("typed")
			b.click("l")
			if name == "asks" {
				if !b.wait(5*time.Second, func() bool { return w.departs != nil && w.departs.asks }) {
					t.Fatal("the user isn't asked")
				}
				w.takeStep(w.departs)
			}
			b.title("b")
			k := w.kept[0]
			if k == nil {
				t.Fatal("not kept")
			}
			time.Sleep(300 * time.Millisecond)
			b.frame()
			ended := k.ended.Load() != nil
			w.goBack(-1)
			if w.web.page != k.page {
				t.Errorf("Back loads the page again; it was ended: %v", ended)
			}
		})
	}
}
