package devtools

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func plainSite(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><title>x</title><p>text"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/"
}

// A crash of the tab is told once, again to whoever enables the domain while it
// lasts, and so is the page that comes after.
func TestInspectorCrash(t *testing.T) {
	o := newOwn(t, plainSite(t))
	events := func() (l []string) {
		o.b.tick()
		for _, m := range o.take() {
			if _, name, ok := strings.Cut(m, `"method":"`); ok {
				l = append(l, name[:strings.Index(name, `"`)])
			}
		}
		return l
	}
	is := func(when string, want ...string) {
		t.Helper()
		if got := events(); !slices.Equal(got, want) {
			t.Errorf("%s: %q, not %q", when, got, want)
		}
	}
	enable := func() { o.s.Receive([]byte(`{"id":1,"method":"Inspector.enable"}`)) }
	enable()
	is("a page that is well")
	page := o.b.page
	o.b.page = nil
	o.s.Crashed()
	o.s.Shows()
	o.s.Crashed()
	is("a crash", "Inspector.targetCrashed")
	enable()
	is("enabled after it", "Inspector.targetCrashed")
	o.b.page = page
	o.s.Shows()
	is("a page again", "Inspector.targetReloadedAfterCrash")
	enable()
	is("enabled again")
}

// The answers are those of Chromium 162 for a page without tools.
func TestWebMCP(t *testing.T) {
	o := newOwn(t, plainSite(t))
	id := o.s.FrameID()
	for _, c := range []struct{ method, params, want string }{
		{"invokeTool", `{"frameId":"x","toolName":"t","input":{}}`, `"code":-32000,"message":"WebMCP domain is not enabled"`},
		{"disable", ``, `"result":{}`},
		{"enable", ``, `"result":{}`},
		{"enable", ``, `"result":{}`},
		{"invokeTool", `{"frameId":"x","input":{}}`, `"code":-32602,"message":"No frame for given id found"`},
		{"invokeTool", `{}`, `"code":-32602,"message":"Invalid parameters"`},
		{"invokeTool", `{"frameId":"` + id + `","input":{}}`, `"message":"Exactly one of toolId and toolName must be specified"`},
		{"invokeTool", `{"frameId":"` + id + `","toolName":"t","input":{}}`, `"code":-32602,"message":"Tool not found"`},
		{"invokeTool", `{"frameId":"` + id + `","toolId":"7","input":{"a":1}}`, `"code":-32602,"message":"Invalid toolId"`},
		{"cancelInvocation", `{"invocationId":"x"}`, `"code":-32602,"message":"Invalid invocation id"`},
		{"disable", ``, `"result":{}`},
	} {
		if got := strings.Join(o.do("WebMCP."+c.method, c.params), "\n"); !strings.Contains(got, c.want) {
			t.Errorf("%s %s: %s, not %s", c.method, c.params, got, c.want)
		}
	}
}

// The client hears of a new document when there is one, and not when the page has gone: it
// would ask for that, and never again after the error.
func TestNoDocumentAfterCrash(t *testing.T) {
	o := newOwn(t, plainSite(t))
	o.do("DOM.enable", "")
	updates := func(when string, want int) {
		t.Helper()
		o.b.tick()
		if n := strings.Count(strings.Join(o.take(), "\n"), `"DOM.documentUpdated"`); n != want {
			t.Errorf("%s: %d updates, not %d", when, n, want)
		}
	}
	page := o.b.page
	o.b.page = nil
	o.s.Shows()
	updates("no page", 0)
	o.b.page = page
	o.s.Shows()
	updates("a page again", 1)
}

// The browser's own tools are with the tab; the page's session within that is told.
func TestInspectorCrashInTab(t *testing.T) {
	o := newOwn(t, plainSite(t))
	var got []string
	s := NewTabSession(o.b, func(m []byte) { got = append(got, string(m)) })
	defer s.Close()
	s.Receive([]byte(`{"id":1,"method":"Target.setAutoAttach","params":{"autoAttach":true,"waitForDebuggerOnStart":false,"flatten":true}}`))
	o.b.tick()
	id := s.Shown().ID()
	if id == "" {
		t.Fatalf("the page has no session of its own: %q", got)
	}
	s.Receive([]byte(`{"id":2,"method":"Inspector.enable","sessionId":"` + id + `"}`))
	o.b.tick()
	page := o.b.page
	told := func(event string) {
		t.Helper()
		o.b.tick()
		n := 0
		for _, m := range got {
			if strings.Contains(m, `"Inspector.`) {
				if n++; !strings.Contains(m, event) || !strings.Contains(m, `"sessionId":"`+id+`"`) {
					t.Errorf("told %s, not %s for %s", m, event, id)
				}
			}
		}
		if n != 1 {
			t.Errorf("%s is told %d times", event, n)
		}
		got = nil
	}
	got = nil
	o.b.page = nil
	s.Crashed()
	s.Shows()
	told("Inspector.targetCrashed")
	o.b.page = page
	s.Shows()
	told("Inspector.targetReloadedAfterCrash")
}
