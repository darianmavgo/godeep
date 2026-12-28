package gomiumgio

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// TestToolsFindAndClose has a client of the tools look for a text, which the window marks
// as its own find bar does, and then close the tab.
func TestToolsFindAndClose(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>Page</title><p>a fox and a fox and a fox`))
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/one")
	first := r.win.tab()
	r.win.openTab(srv.URL+"/two", true)
	other := r.win.tab()
	r.win.setCur(0)
	r.run()
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	s := first.tools.front.Session
	id := 90000
	send := func(method, params string) {
		id++
		s.Receive([]byte(fmt.Sprintf(`{"id":%d,"method":%q,"params":%s,"sessionId":%q}`, id, method, params, s.Shown().ID())))
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); r.run() {
			if time.Now().After(end) {
				t.Fatal("no " + what)
			}
		}
	}
	send("FindInPage.findFirst", `{"query":"fox"}`)
	until("marks", func() bool { return len(first.find.marks) == 3 })
	if first.find.open {
		t.Error("the window's own bar is open")
	}
	send("FindInPage.stop", `{}`)
	until("page without marks", func() bool { l, _ := first.web.page.FoundNow(); return l == nil })
	send("Page.close", `{}`)
	until("closed tab", func() bool { return len(r.win.tabs) == 1 })
	if r.win.tab() != other {
		t.Error("the wrong tab was closed")
	}
}
