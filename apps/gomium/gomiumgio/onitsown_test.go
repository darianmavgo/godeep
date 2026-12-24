package gomiumgio

import (
	"net/http"
	"testing"
	"time"
)

// What happens in the history when a page goes on by itself: as Chromium's
// LocalFrame::NavigationShouldReplaceCurrentHistoryEntry, HttpRefreshScheduler
// and the skipping of entries in NavigationControllerImpl.
func TestPagesThatGoOn(t *testing.T) {
	const say = `<script>onpageshow = () => { document.title = location.pathname + " " + history.length }</script>`
	for _, c := range []struct {
		name, page string
		header     string
		title      string // of the page it leads to
		back       string // where the Back button leads from there
	}{
		{"while it loads", `<script>location = "/end"</script>`, "", "/end 2", "/ 2"},
		{"in the load event", `<script>onload = () => { location = "/end" }</script>`, "", "/end 2", "/ 2"},
		{"after it", `<script>onload = () => setTimeout(() => { location = "/end" }, 50)</script>`, "", "/end 3", "/ 3"},
		{"replace after it", `<script>onload = () => setTimeout(() => location.replace("/end"), 50)</script>`, "", "/end 2", "/ 2"},
		{"a link clicked by a script", `<a id=a href="/end">end</a><script>a.click()</script>`, "", "/end 3", "/ 3"},
		{"a form sent while it loads", `<form action="/end" id=f></form><script>f.submit()</script>`, "", "/end 2", "/ 2"},
		{"a posted form", `<form action="/end" method=post id=f></form><script>onload = () => setTimeout(() => f.submit(), 50)</script>`, "", "/end 3", "/ 3"},
		{"refresh at once", `<meta http-equiv=refresh content="0;url=/end">`, "", "/end 2", "/ 2"},
		{"refresh with no scripts", `<!-- no scripts --><meta http-equiv=Refresh content="1; URL='/end'"><p>wait`, "", "/end 2", "/ 2"},
		{"refresh later", `<meta http-equiv=refresh content="2;url=/end">`, "", "/end 3", "/ 3"},
		{"refresh header", `<p>wait`, "0;url=/end", "/end 2", "/ 2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := newWebSite(t)
			s.page("app.test/", wide+say)
			s.page("app.test/end", wide+say)
			s.at("app.test/mid", func(w http.ResponseWriter, r *http.Request) {
				if c.header != "" {
					w.Header().Set("Refresh", c.header)
				}
				sendHTML(w, "%s", "<title>mid</title>"+c.page)
			})
			b := s.open(t, s.profile(), "https://app.test/")
			b.title("/ 1")
			w := b.win.tab()
			w.navigate("https://app.test/mid", true)
			b.title(c.title)
			if !w.can(-1) {
				t.Fatal("no way back")
			}
			w.goBack(-1)
			b.title(c.back)
			if w.at != 0 {
				t.Errorf("Back leads to entry %d", w.at)
			}
			w.goBack(1)
			b.title(c.title)
			// The page's own script goes to every entry, also to those the button passes by.
			// Such a page is as it was: it doesn't send the user on once more, unless it
			// was left while it loaded.
			if c.title == "/end 3" {
				b.wait(time.Second, func() bool { return w.web.has() && !w.loading })
				kept := w.kept[w.at-1] != nil
				w.traverse(w.at - 1)
				if kept {
					b.title("mid")
					b.never("it goes on again", func() bool { return w.title() != "mid" })
				} else {
					b.title(c.title)
				}
			}
		})
	}
}
