package gomiumgio

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestOutsideBlankAddress has a client load a picture of this machine into empty pages. As in
// Chromium 162, only the first page of a tab may, and one that a page of this machine leads to.
func TestOutsideBlankAddress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/i.svg" {
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<title>page</title><p>text"))
	}))
	defer srv.Close()
	a := attachTo(t, "about:blank")
	a.value("", "Target.setDiscoverTargets", `{"discover":true}`)
	a.value("", "Target.setAutoAttach", tabsFirst)
	_, s := a.tab(`{"url":"about:blank"}`)
	picture := func(where, want string) {
		t.Helper()
		js := `new Promise(r => { const i = new Image; i.onload = () => r('loads'); i.onerror = () => r('fails'); i.src = '` + srv.URL + `/i.svg?' + Math.random() })`
		if got := a.value(s, "Runtime.evaluate", `{"awaitPromise":true,"expression":"`+js+`"}`, "result", "value"); got != want {
			t.Errorf("%s: the picture %s, want %s", where, got, want)
		}
	}
	page := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	picture("the first page of the tab", "loads")
	a.value(s, "Page.navigate", `{"url":"`+page+`/"}`)
	a.becomes(s, "document.title", "page")
	picture("a page of this machine", "loads")
	a.value(s, "Page.navigate", `{"url":"about:blank"}`)
	a.becomes(s, "location.href + origin", "about:blanknull")
	picture("an empty page after it", "fails")
	a.value(s, "Page.navigate", `{"url":"`+page+`/"}`)
	a.becomes(s, "document.title", "page")
	a.value(s, "Runtime.evaluate", `{"expression":"location = 'about:blank'"}`)
	a.becomes(s, "location.href", "about:blank")
	picture("an empty page that the page leads to", "loads")
	a.value(s, "Page.navigate", `{"url":"data:text/html,<title>data</title>"}`)
	a.becomes(s, "document.title", "data")
	picture("a data: page", "fails")
}
