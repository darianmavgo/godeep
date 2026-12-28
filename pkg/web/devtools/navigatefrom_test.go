package devtools

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A tool may say which page led to an address. The page and its server see that by the
// policy, which is Chromium's usual one if the tool gives none.
func TestNavigateFrom(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, "<title>%s</title>", r.Header.Get("Referer"))
	}))
	defer s.Close()
	b := newTab(t, s.URL)
	c := connect(t, b)
	b.shown = c.s.Shows
	c.ask("Page.enable", "")
	for _, one := range []struct{ params, want string }{
		{`"referrer":"http://a.test/b?c#d"`, "http://a.test/"},
		{`"referrer":"http://a.test/b?c#d","referrerPolicy":"unsafeUrl"`, "http://a.test/b?c"},
		{`"referrer":"http://a.test/b","referrerPolicy":"noReferrer"`, ""},
		{`"referrer":"https://a.test/b"`, ""},
		{`"referrer":"no address"`, ""},
		{`"transitionType":"link"`, ""},
	} {
		c.ask("Page.navigate", `{"url":"`+s.URL+`/next",`+one.params+`}`)
		got, _ := c.ask("Runtime.evaluate", `{"expression":"document.title + '|' + document.referrer"}`)
		if !strings.Contains(got, `"`+one.want+"|"+one.want+`"`) {
			t.Errorf("%s: the server and the page got %s, want %q", one.params, got, one.want)
		}
	}
}
