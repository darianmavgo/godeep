package gomiumgio

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestOutsideWrites has a client fill an empty page the way Puppeteer's setContent does: the
// document tells its steps anew, and a picture from this machine loads only in the first
// document of a tab, as in Chromium.
func TestOutsideWrites(t *testing.T) {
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
	a.value(s, "Page.enable", "")
	a.value(s, "Page.setLifecycleEventsEnabled", `{"enabled":true}`)
	writes := func(want string) {
		t.Helper()
		a.value(s, "Runtime.evaluate", `{"expression":"document.open(); document.write('<img src=`+srv.URL+`/i.svg>'); document.close()"}`)
		for part(a.event(s, "Page.lifecycleEvent").Params, "name") != "init" { // those before were of the document that is gone
		}
		steps := []string{"init"}
		for steps[len(steps)-1] != "load" {
			steps = append(steps, part(a.event(s, "Page.lifecycleEvent").Params, "name"))
		}
		if len(steps) != 3 || steps[1] != "DOMContentLoaded" {
			t.Errorf("the written document came to %q", steps)
		}
		if got := a.value(s, "Runtime.evaluate", `{"expression":"document.images[0].naturalWidth"}`, "result", "value"); got != want {
			t.Errorf("the picture is %s wide, want %s", got, want)
		}
	}
	writes("9")

	a.value(s, "Page.addScriptToEvaluateOnNewDocument", `{"source":"window.early = [document.readyState, document.childNodes.length, document.documentElement].join(); new MutationObserver(l => window.seen = l[0].addedNodes[0].localName).observe(document, {childList: true})"}`)
	a.value(s, "Page.navigate", `{"url":"`+srv.URL+`/"}`)
	a.becomes(s, "early + document.title + document.childNodes.length + window.seen", "loading,0,page1html")
	a.value(s, "Page.navigate", `{"url":"about:blank"}`)
	a.becomes(s, "location.href + origin", "about:blanknull")
	writes("0")
}
