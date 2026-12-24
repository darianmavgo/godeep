package gomiumgio

import (
	"strings"
	"testing"
	"time"
)

// Addresses that stand for no page: scripts, and other apps'.
func TestAddressesWithoutAPage(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/", wide+`<title>App</title><a id=coded href="javascript:void(document.title='a%20b')">coded</a><a id=text href="javascript:'<title>made</title>new'">text</a>
		<a id=mail href="mailto:a@b.test">mail</a><a id=tel href="tel:123">tel</a><a id=zoom href="zoommtg://x">zoom</a><button id=byscript onclick="location.href = 'javascript:void(document.title=1+2)'">s</button>
		<button id=clicked onclick="coded.click()">c</button>`)
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("App")
	w := b.win.tab()
	stays := func(what string) {
		t.Helper()
		if w.err != nil || w.addressNow() != "https://app.test/" || len(w.history) != 1 {
			t.Errorf("%s: at %s of %q, error %v", what, w.addressNow(), w.history, w.err)
		}
	}
	w.navigate(`javascript:void(document.title = "typed " + location.pathname)`, true)
	b.title("typed /")
	stays("a typed script")
	w.navigate(`JavaScript:document.title=%22coded%22;void 0`, true)
	b.title("coded")
	b.click("coded")
	b.title("a b")
	b.click("byscript")
	b.title("3")
	b.click("clicked")
	b.title("a b")
	stays("a page's scripts")

	said := func(text string) {
		t.Helper()
		if !b.wait(5*time.Second, func() bool {
			for _, c := range w.web.page.ConsoleSnapshot() {
				if strings.Contains(c.Text, text) {
					return true
				}
			}
			return false
		}) {
			t.Errorf("the console doesn't say %q: %v", text, w.web.page.ConsoleSnapshot())
		}
		stays(text)
	}
	for id, to := range map[string]string{"mail": "mailto:a@b.test", "tel": "tel:123", "zoom": "zoommtg://x"} {
		b.click(id)
		said("Failed to launch '" + to + "' because the scheme does not have a registered handler.")
	}
	w.navigate("mailto:x@y.test", true)
	stays("mailto: typed")

	b.click("text")
	b.title("made")
	stays("a script's text")
}

// A script that a site has the user paste doesn't run in another's page, nor any
// in the browser's own pages.
func TestSecurityPastedScript(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/", wide+`<title>App</title>`)
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("App")
	w := b.win.tab()
	for _, c := range [][3]string{
		{"", "javascript:alert(1)", "alert(1)"},
		{"", " JavaScript: javascript:x()", "x()"},
		{"javascript", "javascript:", "javascript:"}, // typed
		{"javascript:x(", "javascript:x()", "javascript:x()"},
		{"", "https://a.test/", "https://a.test/"},
	} {
		w.barWas = c[0]
		w.bar.SetText(c[1])
		w.pasted()
		if got := w.bar.Text(); got != c[2] {
			t.Errorf("%q after %q is %q, not %q", c[1], c[0], got, c[2])
		}
	}
	w.bar.SetText("")
	w.typed = false
	w.navigate(BookmarksURL, true)
	if !b.wait(5*time.Second, func() bool { return w.web.url() == BookmarksURL }) {
		t.Fatalf("at %s", w.web.url())
	}
	title := w.title()
	w.navigate("javascript:void(document.title='bad')", true)
	b.never("a script runs in a page of the browser's", func() bool { return w.title() != title })
}
