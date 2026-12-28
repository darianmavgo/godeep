package gomiumgio

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/darianmavgo/gomium/web/ws"
)

// TestOutsideNavigates has a client send a tab and a frame to addresses of all kinds. Each
// answer is of the load that it is for, and what the client asks next is of its page.
func TestOutsideNavigates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/none":
			w.WriteHeader(http.StatusNoContent)
			return
		case "/file":
			w.Header().Set("Content-Disposition", "attachment; filename=a.txt")
			_, _ = w.Write([]byte("a"))
			return
		case "/framed":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<title>at /framed</title><iframe src=/within></iframe>"))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprintf(w, "<title>at %s</title><p>text", r.URL.Path)
	}))
	defer srv.Close()
	a := attachTo(t, "about:blank")
	a.value("", "Target.setDiscoverTargets", `{"discover":true}`)
	a.value("", "Target.setAutoAttach", tabsFirst)
	id, s := a.tab(`{"url":"about:blank"}`)
	a.value(s, "Page.createIsolatedWorld", `{"frameId":"`+id+`","worldName":"w"}`)
	a.value(s, "Network.enable", "")
	a.value(s, "Performance.enable", "") // which counts what frames do while they load
	navigates := func(params string) (loader, why, saved string) {
		m := a.ask(s, "Page.navigate", params)
		if m.Error != nil {
			t.Fatalf("%s: %+v", params, m.Error)
		}
		return part(m.Result, "loaderId"), part(m.Result, "errorText"), part(m.Result, "isDownload")
	}
	seen := map[string]bool{"": true}
	for i := range 8 {
		loader, why, _ := navigates(fmt.Sprintf(`{"url":"%s/p%d"}`, srv.URL, i))
		if why != "" || seen[loader] {
			t.Errorf("page %d: loader %q, %q", i, loader, why)
		}
		seen[loader] = true
		if got := a.value(s, "Runtime.evaluate", `{"expression":"document.title"}`, "result", "value"); got != fmt.Sprintf("at /p%d", i) {
			t.Errorf("after the answer for page %d a script finds %q", i, got)
		}
	}
	if loader, why, _ := navigates(`{"url":"` + srv.URL + `/p7#part"}`); loader != "" || why != "" {
		t.Errorf("within the page: loader %q, %q", loader, why)
	}
	for _, c := range []struct{ path, why, saved string }{{"/none", "net::ERR_ABORTED", "false"}, {"/file", "net::ERR_ABORTED", "true"}} {
		if _, why, saved := navigates(`{"url":"` + srv.URL + c.path + `"}`); why != c.why || saved != c.saved {
			t.Errorf("%s: %q, a file: %s", c.path, why, saved)
		}
	}
	a.becomes(s, "document.title", "at /p7")

	a.value(s, "Fetch.enable", `{"patterns":[{"urlPattern":"*/barred"}]}`)
	for _, c := range []struct{ reason, why string }{{"BlockedByClient", "net::ERR_BLOCKED_BY_CLIENT"}, {"InternetDisconnected", "net::ERR_INTERNET_DISCONNECTED"}} {
		going := a.send(s, "Page.navigate", `{"url":"`+srv.URL+`/barred"}`)
		held := a.event(s, "Fetch.requestPaused")
		a.value(s, "Fetch.failRequest", `{"requestId":"`+part(held.Params, "requestId")+`","errorReason":"`+c.reason+`"}`)
		if got := part(a.next("the answer", func(m message) bool { return m.ID == going }).Result, "errorText"); got != c.why {
			t.Errorf("%s: %q", c.reason, got)
		}
	}
	a.value(s, "Fetch.disable", "")

	navigates(`{"url":"` + srv.URL + `/framed"}`)
	a.becomes(s, "frames[0].document.title", "at /within")
	tree := a.value(s, "Page.getFrameTree", "", "frameTree", "childFrames")
	_, rest, _ := strings.Cut(tree, `"id":"`)
	frame, _, _ := strings.Cut(rest, `"`)
	if loader, why, _ := navigates(`{"url":"` + srv.URL + `/other","frameId":"` + frame + `"}`); loader == "" || why != "" {
		t.Errorf("the frame: loader %q, %q", loader, why)
	}
	a.becomes(s, "document.title + frames[0].document.title", "at /framedat /other")
	if m := a.ask(s, "Page.navigate", `{"url":"`+srv.URL+`/other","frameId":"none"}`); m.Error == nil {
		t.Error("there is no such frame, but it went")
	}
}

// send is ask, for an answer that comes later.
func (a *attached) send(session, method, params string) (id int) {
	a.t.Helper()
	a.id++
	if err := a.conn.WriteMessage(ws.OpText, fmt.Appendf(nil, `{"id":%d,"sessionId":%q,"method":%q,"params":%s}`, a.id, session, method, params)); err != nil {
		a.t.Fatal(err)
	}
	return a.id
}
