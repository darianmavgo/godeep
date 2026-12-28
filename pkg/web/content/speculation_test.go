package content

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

// What a page may have asked for ahead: by links, by rules at once, and by
// rules when the mouse is over a link or its button goes down there. The
// answers can be used once, from the page that wanted them.
func TestSpeculation(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	var other string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := r.Header.Get("Sec-Purpose"); p != "" {
			mu.Lock()
			asked = append(asked, strings.TrimSpace(fmt.Sprintf("%s %s %s", r.URL.Path, p, r.Header.Get("Sec-Speculation-Tags"))))
			mu.Unlock()
		}
		switch r.URL.Path {
		case "/bad":
			w.WriteHeader(404)
		case "/leads":
			http.Redirect(w, r, "/there", http.StatusFound)
		case "/leads-away":
			http.Redirect(w, r, other+"/away", http.StatusFound)
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, "<!doctype html><title>%s</title>", r.URL.Path)
	}))
	defer srv.Close()
	other = strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	const links = `<p><a id=a href=/a class=c>a</a> <a id=b href=/b rel=noreferrer>b</a> <a id=mail href=mailto:x>m</a></p>`
	rules := func(s string) string { return `<script type=speculationrules>` + s + `</script>` }
	for _, c := range []struct {
		name, html, csp string
		hover, press    string
		off             bool
		want            []string
		warns           string
		title           string
	}{
		{name: "links", html: `<link rel=prefetch href=/p1><link rel="prefetch" as=script href=/p2>`, want: []string{"/p1 prefetch", "/p2 prefetch"}},
		{name: "links, by policy", html: `<link rel=prefetch href=/p1>`, csp: "default-src 'none'"},
		{name: "links, a refused one is reported", html: `<link rel=prefetch href="{other}/p1"><script>addEventListener("securitypolicyviolation", (e) => { document.title = e.effectiveDirective + " " + e.blockedURI.replace(/.*\//, "") })</script>`,
			csp: "default-src 'self' 'unsafe-inline'", title: "default-src p1"},
		{name: "links, one directive is enough", html: `<link rel=prefetch href=/p1>`, csp: "default-src 'none'; img-src 'self'", want: []string{"/p1 prefetch"}},
		{name: "list", html: rules(`{"tag":"all","prefetch":[{"urls":["/a","/a#x","/b"],"tag":"one"}]}`), want: []string{`/a prefetch "all", "one"`, `/b prefetch "all", "one"`}},
		{name: "prerender", html: rules(`{"prerender":[{"urls":["/a"]}]}`), want: []string{"/a prefetch;prerender null"}},
		{name: "another site", html: rules(`{"prefetch":[{"urls":["{other}/x"],"tag":"t"}],"prerender":[{"urls":["{other}/y"]}]}`), want: []string{"/x prefetch"}},
		{name: "another site, weak policy", html: rules(`{"prefetch":[{"urls":["{other}/x"],"referrer_policy":"unsafe-url"}]}`)},
		{name: "through a proxy", html: rules(`{"prefetch":[{"urls":["/a","{other}/x"],"requires":["anonymous-client-ip-when-cross-origin"]}]}`), want: []string{"/a prefetch null"}},
		{name: "redirects", html: rules(`{"prefetch":[{"urls":["/leads","/leads-away"]}]}`), want: []string{"/leads prefetch null", "/leads-away prefetch null", "/there prefetch null"}},
		{name: "links of the document at once", html: links + rules(`{"prefetch":[{"where":{"href_matches":"/*"},"eagerness":"immediate"}]}`), want: []string{"/a prefetch null", "/b prefetch null"}},
		{name: "a link that comes later", html: rules(`{"prefetch":[{"where":{"selector_matches":".late"},"eagerness":"immediate"}]}`) +
			`<script>setTimeout(()=>{const a=document.createElement('a');a.href='/late';a.className='late';document.body.append(a)},30)</script>`, want: []string{"/late prefetch null"}},
		{name: "not before the mouse", html: links + rules(`{"prefetch":[{"where":{"href_matches":"/*"}}]}`)},
		{name: "hover, moderate", html: links + rules(`{"prefetch":[{"where":{"and":[{"href_matches":"/*"},{"not":{"selector_matches":"#b"}}]},"eagerness":"moderate"}]}`), hover: "a", want: []string{"/a prefetch null"}},
		{name: "hover, not that one", html: links + rules(`{"prefetch":[{"where":{"and":[{"href_matches":"/*"},{"not":{"selector_matches":"#b"}}]},"eagerness":"moderate"}]}`), hover: "b"},
		{name: "hover, conservative", html: links + rules(`{"prefetch":[{"where":{"href_matches":"/*"}}]}`), hover: "a"},
		{name: "press, conservative", html: links + rules(`{"prefetch":[{"where":{"href_matches":"/*"}}]}`), press: "a", want: []string{"/a prefetch null"}},
		{name: "press, a list", html: links + rules(`{"prefetch":[{"urls":["/b"],"eagerness":"conservative"}]}`), press: "b", want: []string{"/b prefetch null"}},
		{name: "off", html: rules(`{"prefetch":[{"urls":["/a"]}]}`), off: true},
		{name: "by policy", html: rules(`{"prefetch":[{"urls":["/a"]}]}`), csp: "script-src 'self'"},
		{name: "by policy, allowed", html: rules(`{"prefetch":[{"urls":["/a"]}]}`), csp: "script-src 'self' 'inline-speculation-rules'", want: []string{"/a prefetch null"}},
		{name: "one bad rule", html: rules(`{"prefetch":[{"urls":["/a"],"what":1},{"urls":["/b"]}]}`), want: []string{"/b prefetch null"}, warns: `A rule contains an unknown key: "what".`},
		{name: "no JSON", html: rules(`[]`), warns: "Parsed JSON must be an object."},
	} {
		t.Run(c.name, func(t *testing.T) {
			mu.Lock()
			asked = nil
			mu.Unlock()
			f := fetch.New()
			defer f.Close()
			m, err := mode.Builtin().Mode("chromium162", mode.Platform())
			if err != nil {
				t.Fatal(err)
			}
			if c.off {
				m = m.With("preference.net.network_prediction_options", "2")
			}
			f.SetMode(m)
			h := http.Header{}
			if c.csp != "" {
				h.Set("Content-Security-Policy", c.csp)
			}
			p, err := LoadHTMLWithOptions(context.Background(), srv.URL+"/index", "<!doctype html><body>"+strings.ReplaceAll(c.html, "{other}", other),
				Options{Fetcher: f, Header: h, ViewportWidth: 800, ViewportHeight: 600})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			turn := func(d time.Duration) {
				if p.Runtime == nil {
					time.Sleep(d)
				} else if err := p.Runtime.Settle(t.Context(), d, time.Second); err != nil {
					t.Fatal(err)
				}
				time.Sleep(100 * time.Millisecond) // what is asked for ahead isn't waited for
			}
			turn(100 * time.Millisecond)
			var at *dom.Node
			p.Doc.Walk(func(n *dom.Node) {
				if id := n.Get("id"); id != "" && (id == c.hover || id == c.press) {
					at = n
				}
			})
			if at != nil {
				if c.hover != "" {
					p.pointedAt(at)
				} else {
					p.pressedOn(at)
				}
			}
			turn(400 * time.Millisecond)
			for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				mu.Lock()
				n := len(asked)
				mu.Unlock()
				if n >= len(c.want) {
					break
				}
			}
			time.Sleep(50 * time.Millisecond) // for one too many
			mu.Lock()
			got := slices.Clone(asked)
			mu.Unlock()
			slices.Sort(got)
			if !slices.Equal(got, c.want) {
				t.Errorf("asked for %q, want %q (%q)", got, c.want, p.Warnings)
			}
			if c.title != "" {
				p.Tick()
				p.Tick()
				if v, _ := p.EvalV8(t.Context(), "document.title"); v != c.title {
					t.Errorf("titled %q, want %q", v, c.title)
				}
			}
			if c.warns != "" && !strings.Contains(strings.Join(p.Warnings, "\n"), c.warns) {
				t.Errorf("warned %q", p.Warnings)
			}
			if c.name == "list" || c.name == "another site" {
				address := srv.URL + "/a"
				if c.name == "another site" {
					address = other + "/x"
				}
				take := func() string {
					res, err := f.Do(context.Background(), fetch.Request{URL: address, Mode: "navigate", Dest: "document", InitiatorOrigin: srv.URL, Ahead: p.Referral(address, nil).Ahead.Take(address)})
					if err != nil {
						t.Fatal(err)
					}
					return string(res.Body)
				}
				asks := len(got)
				if s := take(); !strings.Contains(s, "<title>/") {
					t.Error(s)
				}
				mu.Lock()
				if len(asked) != asks {
					t.Error("asked again")
				}
				mu.Unlock()
				if res, err := p.spec.pages.Take(address)(context.Background()); res != nil || err != nil {
					t.Error("it can be used twice")
				}
			}
		})
	}
}

// Each row about speculation rules does what it says.
func TestSpeculationRows(t *testing.T) {
	type ask struct{ path, priority string }
	const three = `<a id=a href=/a>a</a> <a id=b href=/b>b</a><script type=speculationrules>{"prefetch":[{"where":{"href_matches":"/*"},"eagerness":"%s"}]}</script>`
	const now = `<script type=speculationrules>{"prefetch":[{"urls":["/a","/b"]}]}</script>`
	for _, c := range []struct {
		row, value, html string
		hover            bool          // over a, else its button goes down
		slow             time.Duration // the server takes so long
		asked            string        // the pages that were asked for ahead
		usable           string        // those that somebody who goes there gets
		priority         string
	}{
		{row: "speculation.rules", value: "true", html: now, asked: "/a /b", usable: "/a /b"},
		{row: "speculation.most_immediate", value: "1", html: now, asked: "/a", usable: "/a"},
		{row: "speculation.most_pointed", value: "1", html: fmt.Sprintf(three, "conservative"), asked: "/a /b", usable: "/b"},
		{row: "speculation.keep_seconds", value: "1", html: now, slow: 1500 * time.Millisecond, asked: "/a /b"},
		{row: "speculation.within_ms", value: "400", html: now, slow: 1500 * time.Millisecond, asked: "/a /b"},
		{row: "speculation.wait_ms", value: "20", html: now, slow: 1500 * time.Millisecond, asked: "/a /b"},
		{row: "speculation.most_kilobytes", value: "0", html: now, asked: "/a /b", usable: "/a /b"}, // 0: no limit but that of all answers
		{row: "speculation.most_kilobytes", value: "1", html: now, asked: "/a /b"},
		{row: "speculation.moderate_hover_ms", value: "60000", html: fmt.Sprintf(three, "moderate"), hover: true},
		{row: "speculation.eager_hover_ms", value: "60000", html: fmt.Sprintf(three, "eager"), hover: true},
		{row: "request.priority.speculation_eager", value: "u=6", html: fmt.Sprintf(three, "eager"), hover: true, asked: "/a /b", usable: "/a /b", priority: "u=6"},
		{row: "request.priority.speculation_moderate", value: "u=6", html: fmt.Sprintf(three, "moderate"), hover: true, asked: "/a /b", usable: "/a /b", priority: "u=6"},
		{row: "request.priority.speculation_conservative", value: "u=6", html: fmt.Sprintf(three, "conservative"), asked: "/a /b", usable: "/a /b", priority: "u=6"},
	} {
		t.Run(c.row+" "+c.value, func(t *testing.T) {
			var mu sync.Mutex
			var asked []ask
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Sec-Purpose") != "" {
					mu.Lock()
					asked = append(asked, ask{r.URL.Path, r.Header.Get("Priority")})
					mu.Unlock()
					time.Sleep(c.slow)
				}
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte("<!doctype html>" + strings.Repeat("a", 2000)))
			}))
			defer srv.Close()
			f := fetch.New()
			defer f.Close()
			m, err := mode.Builtin().Mode("chromium162", mode.Platform())
			if err != nil {
				t.Fatal(err)
			}
			f.SetMode(m.With(c.row, c.value))
			f.Client = srv.Client()
			p, err := LoadHTMLWithOptions(t.Context(), srv.URL+"/index", "<!doctype html><body>"+c.html, Options{Fetcher: f, ViewportWidth: 800, ViewportHeight: 600})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			for _, id := range []string{"a", "b"} {
				p.Doc.Walk(func(n *dom.Node) {
					if n.Get("id") == id && c.hover {
						p.pointedAt(n)
					} else if n.Get("id") == id {
						p.pressedOn(n)
					}
				})
				if err := p.Runtime.Settle(t.Context(), 300*time.Millisecond, time.Second); err != nil {
					t.Fatal(err)
				}
			}
			for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				mu.Lock()
				n := len(asked)
				mu.Unlock()
				if n >= len(strings.Fields(c.asked)) {
					break
				}
			}
			time.Sleep(50 * time.Millisecond) // for one too many
			var usable []string
			for _, at := range []string{"/a", "/b"} {
				if res, _ := p.Referral(srv.URL+at, nil).Ahead.Take(srv.URL + at)(t.Context()); res != nil {
					usable = append(usable, at)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			var paths []string
			for _, a := range asked {
				paths = append(paths, a.path)
				if c.priority != "" && a.priority != c.priority {
					t.Errorf("priority %q", a.priority)
				}
			}
			slices.Sort(paths)
			if got := strings.Join(paths, " "); got != c.asked {
				t.Errorf("asked for %q, want %q", got, c.asked)
			}
			if got := strings.Join(usable, " "); got != c.usable {
				t.Errorf("could use %q, want %q", got, c.usable)
			}
		})
	}
}
