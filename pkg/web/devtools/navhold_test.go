package devtools

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// TestCommandsWaitForPage: what is asked of a page while another is on its way is asked of
// that one, and what the browser itself answers doesn't wait.
func TestCommandsWaitForPage(t *testing.T) {
	go_, asked := make(chan bool), make(chan string, 9)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/one" {
			asked <- r.URL.Path
			<-go_
		}
		if r.URL.Path == "/nothing" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><title>" + r.URL.Path + "</title><script>1</script>"))
	}))
	defer srv.Close()
	b := newTab(t, srv.URL+"/one")
	c := connect(t, b)
	b.tick()
	l := newLeaving(c.s)
	defer l.close()
	did := make(chan string, 9)
	do := func(what string) func() { return func() { did <- what } }
	none := func(when string) {
		t.Helper()
		select {
		case what := <-did:
			t.Errorf("%s: %s didn't wait", when, what)
		case <-time.After(20 * time.Millisecond):
		}
	}
	got := func(want string) {
		t.Helper()
		var all []string
		for range strings.Fields(want) {
			select {
			case what := <-did:
				all = append(all, what)
			case <-time.After(10 * time.Second):
				t.Fatalf("%v came, not %s", all, want)
			}
		}
		if strings.Join(all, " ") != want {
			t.Errorf("%v, want %s", all, want)
		}
	}
	if l.keep("Runtime.evaluate", do("early")) {
		t.Error("it waits for nothing")
	}
	load := func(path string) {
		go func() {
			_, _ = b.fetcher.Do(fetch.WithWatch(t.Context(), &b.watch), fetch.Request{Method: http.MethodGet, URL: srv.URL + path, Mode: "navigate", Dest: "document"})
		}()
		<-asked
	}

	l.begins(srv.URL + "/nothing")
	load("/nothing")
	for _, m := range []string{"Runtime.evaluate", "DOM.getDocument", "Page.getResourceTree"} {
		if !l.keep(m, do(m)) {
			t.Errorf("%s doesn't wait", m)
		}
	}
	for _, m := range []string{"Runtime.runIfWaitingForDebugger", "Runtime.terminateExecution", "Debugger.resume", "Network.enable", "Fetch.continueRequest", "Page.handleJavaScriptDialog", "Page.navigate"} {
		if l.keep(m, do(m)) {
			t.Errorf("%s waits", m)
		}
	}
	none("on its way")
	go_ <- true // there is no page
	got("Runtime.evaluate DOM.getDocument Page.getResourceTree")

	l.begins(srv.URL + "/never") // it doesn't even ask
	l.keep("CSS.enable", do("CSS.enable"))
	none("a page that is never asked for")
	got("CSS.enable")

	b.Navigate("about:blank")
	b.tick()
	l.begins("mailto:somebody")
	if l.keep("CSS.enable", do("CSS.enable")) {
		t.Error("it waits for a letter")
	}
}
