package devtools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// goesLater is a tab that only goes somewhere when arrive is called, as one does whose
// server takes its time.
type goesLater struct {
	*tab
	to string
}

func (g *goesLater) Navigate(address string) { g.to = address }

func (g *goesLater) arrive() { g.tab.Navigate(g.to) }

// TestHeldCommands has commands right after Page.navigate wait for the new page, as in
// Chromium, but not for an address that never becomes one.
func TestHeldCommands(t *testing.T) {
	at := site(t, map[string]string{"/": "<title>One</title>", "/two": "<title>Two</title>", "/a.zip": "PK"})
	b := &goesLater{tab: newTab(t, at+"/")}
	var said []string
	s := NewSession(b, func(m []byte) {
		if !strings.HasPrefix(string(m), `{"method"`) {
			b.mu.Lock()
			said = append(said, string(m))
			b.mu.Unlock()
		}
	})
	t.Cleanup(s.Close)
	b.shown = s.Shows
	n := 0
	send := func(method, params string) int {
		n++
		s.Receive([]byte(fmt.Sprintf(`{"id":%d,"method":%q,"params":%s}`, n, method, params)))
		b.tick()
		return n
	}
	answer := func(id int, wait time.Duration) string {
		for end := time.Now().Add(wait); ; time.Sleep(time.Millisecond) {
			b.tick()
			b.mu.Lock()
			i := slices.IndexFunc(said, func(m string) bool {
				var a struct{ ID int }
				return json.Unmarshal([]byte(m), &a) == nil && a.ID == id
			})
			got := ""
			if i >= 0 {
				got = said[i]
			}
			b.mu.Unlock()
			if got != "" || time.Now().After(end) {
				return got
			}
		}
	}
	const wait = 10 * time.Second
	title := `{"expression":"document.title"}`
	promised := send("Runtime.evaluate", `{"expression":"new Promise(() => {})","awaitPromise":true}`)

	both := []int{n + 1, n + 2} // the second comes before the tab has begun to go
	s.Receive([]byte(fmt.Sprintf(`{"id":%d,"method":"Page.navigate","params":{"url":%q}}`, both[0], at+"/two")))
	s.Receive([]byte(fmt.Sprintf(`{"id":%d,"method":"Runtime.evaluate","params":%s}`, both[1], title)))
	n += 2
	held, free := send("Runtime.evaluate", title), send("Page.getNavigationHistory", `{}`)
	if answer(free, wait) == "" {
		t.Error("a command for the browser waits for the page")
	}
	if got := answer(held, 50*time.Millisecond); got != "" {
		t.Error("answered in the old page:", got)
	}
	b.arrive()
	for _, id := range []int{both[1], held} {
		if got := answer(id, wait); !strings.Contains(got, `"Two"`) {
			t.Errorf("in the new page: %q", got)
		}
	}
	if got := answer(promised, wait); !strings.Contains(got, "Inspected target navigated or closed") {
		t.Errorf("a promise of the old page: %q", got)
	}

	for _, to := range []string{at + "/two#part", "mailto:a@b.test", "javascript:void 0"} {
		send("Page.navigate", `{"url":"`+to+`"}`)
		if got := answer(send("Runtime.evaluate", title), wait); !strings.Contains(got, `"Two"`) {
			t.Errorf("%s: %q", to, got)
		}
	}
}

// TestHeldSlowly has a server take longer than commands wait for a page of which there is
// no request, and then pages that never come.
func TestHeldSlowly(t *testing.T) {
	free := make(chan string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			switch how := <-free; how {
			case "":
				w.WriteHeader(http.StatusNoContent)
				return
			case "file":
				w.Header().Set("Content-Disposition", "attachment; filename=a")
			}
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<title>" + r.URL.Path + "</title>"))
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(free) })
	b := newTab(t, srv.URL+"/")
	one, two := newTalker(t, b), newTalker(t, b)
	one.must("Page.enable", `{}`)
	two.must("Runtime.enable", `{}`)
	// goes is a link of the page: no client has asked for it.
	goes := func(path string) (done chan struct{}) {
		done = make(chan struct{})
		opt := content.Options{ViewportWidth: 800, ViewportHeight: 600, Fetcher: b.fetcher, WallClock: true}
		was := b.page
		go func() {
			defer close(done)
			ctx, in := fetch.WithWatch(b.ctx, &b.watch), content.NewIncoming()
			opt.FetchPage(in)(ctx, fetch.Request{Method: http.MethodGet, URL: srv.URL + path, Mode: "navigate", Dest: "document"})
			res, _, err := in.Begin(ctx, nil)
			if err != nil || path == "/three" {
				return
			}
			opt.Answer = res
			p, err := content.LoadHTMLWithOptions(ctx, srv.URL+path, opt.ShowAnswer(res.Header, srv.URL+path, res.Body), opt)
			b.Do(func(*content.Page) { b.shows(was, p, err) })
		}()
		return done
	}
	waits := func() bool {
		l := two.s.leaving.Load()
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.on
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if b.tick(); time.Now().After(end) {
				t.Fatal(what)
			}
		}
	}
	done := goes("/two")
	until("the other client's commands don't wait", waits)
	got := make(chan string, 1)
	ask := func() { two.s.give(func(p *content.Page) { got <- p.URL }, false) }
	if !two.s.leaving.Load().keep("Runtime.evaluate", ask) {
		t.Fatal("a command doesn't wait")
	}
	for end := time.Now().Add(soonAsks + 500*time.Millisecond); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if b.tick(); len(got) > 0 {
			t.Fatal("a command went to " + <-got + " while the server was thinking")
		}
	}
	free <- "page"
	<-done
	until("nothing came", func() bool { return len(got) > 0 })
	if at := <-got; at != srv.URL+"/two" {
		t.Error("the command went to " + at)
	}
	for _, how := range []string{"", "file"} {
		done = goes("/three")
		until("commands don't wait", waits)
		at := time.Now()
		free <- how
		<-done
		until("commands wait on", func() bool { return !waits() })
		if d := time.Since(at); d > soonAsks {
			t.Errorf("%q: commands waited %v for a page that doesn't come", how, d)
		}
	}
	// A client goes in the middle of a navigation.
	done = goes("/four")
	until("commands don't wait", waits)
	two.s.Close()
	until("a client that has gone waits for good", func() bool { return !waits() })
	free <- "page"
	<-done
	b.tick()
}
