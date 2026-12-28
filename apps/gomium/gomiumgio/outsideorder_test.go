package gomiumgio

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// TestOutsideOrder compares what a client hears of a page with empty frames, in its order, with
// what Chromium 162 tells of the same page. #N are the frames and the documents.
func TestOutsideOrder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<title>page</title><iframe name=one></iframe><iframe name=two src=about:blank></iframe>`))
	}))
	defer srv.Close()
	a := attachTo(t, "about:blank")
	a.value("", "Target.setDiscoverTargets", `{"discover":true}`)
	a.value("", "Target.setAutoAttach", tabsFirst)
	_, s := a.tab(`{"url":"about:blank"}`)
	a.becomes(s, "document.readyState", "complete")
	a.value(s, "Page.enable", "")
	a.value(s, "Runtime.enable", "") // which has worlds made for the empty frames
	a.value(s, "Network.enable", "")
	a.value(s, "Page.setLifecycleEventsEnabled", `{"enabled":true}`)

	names := map[string]string{}
	name := func(id string) string {
		if names[id] == "" {
			names[id] = fmt.Sprintf("#%d", len(names))
		}
		return names[id]
	}
	loader := part(a.ask(s, "Page.navigate", `{"url":"`+srv.URL+`/"}`).Result, "loaderId")
	if !regexp.MustCompile(`^[0-9A-F]{32}$`).MatchString(loader) {
		t.Errorf("the document is %q", loader)
	}
	begun, page := false, ""
	var got []string
	for over := false; !over; {
		m := a.next("the page's events", func(m message) bool { return m.Method != "" && m.Session == s })
		at := func(path ...string) string { return part(m.Params, path...) }
		if m.Method == "Page.frameStartedNavigating" && !begun {
			begun, page = true, at("frameId")
		}
		if !begun { // what is left of the empty page
			continue
		}
		line := ""
		switch m.Method {
		case "Page.frameStartedNavigating":
			line = "starts " + name(at("frameId")) + " " + name(at("loaderId"))
		case "Network.requestWillBeSent":
			if at("type") == "Document" {
				line = "request " + name(at("requestId")) + " " + name(at("frameId"))
			}
		case "Page.frameAttached":
			line = "attached " + name(at("frameId"))
		case "Page.frameNavigated":
			line = "navigated " + name(at("frame", "id")) + " " + name(at("frame", "loaderId")) + " " + strings.TrimPrefix(at("frame", "url"), srv.URL)
		case "Page.frameStartedLoading", "Page.frameStoppedLoading":
			line = strings.TrimPrefix(m.Method, "Page.frame") + " " + name(at("frameId"))
			over = m.Method == "Page.frameStoppedLoading" && at("frameId") == page
		case "Page.lifecycleEvent":
			switch at("name") {
			case "init", "DOMContentLoaded", "load":
				line = at("name") + " " + name(at("frameId")) + " " + name(at("loaderId"))
			}
		}
		if line != "" {
			got = append(got, line)
		}
	}
	const want = `starts #0 #1
StartedLoading #0
request #1 #0
init #0 #1
navigated #0 #1 /
attached #2
init #2 #3
init #2 #3
navigated #2 #3 about:blank
StartedLoading #2
DOMContentLoaded #2 #3
load #2 #3
StoppedLoading #2
attached #4
init #4 #5
init #4 #5
navigated #4 #5 about:blank
StartedLoading #4
DOMContentLoaded #4 #5
load #4 #5
StoppedLoading #4
DOMContentLoaded #0 #1
load #0 #1
StoppedLoading #0`
	if g := strings.Join(got, "\n"); g != want {
		t.Errorf("Gomium tells\n%s\nand Chromium\n%s", g, want)
	}
}
