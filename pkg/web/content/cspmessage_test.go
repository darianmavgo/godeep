package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// The console says in Chromium 162's words what a policy has blocked.
func TestPolicyMessages(t *testing.T) {
	const policy = "default-src 'self'; script-src 'self' 'nonce-x' 'unsafe-inline'; connect-src  'self'   a.test"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/away" {
			http.Redirect(w, r, "https://b.test/there", http.StatusFound)
			return
		}
		w.Header().Set("Content-Security-Policy", policy)
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<!doctype html><body onclick="x()"><script nonce=x>seen = []; addEventListener("securitypolicyviolation", e => { if (/connect|frame/.test(e.violatedDirective)) { seen.push(e.blockedURI); seen.sort((a, b) => a < b ? 1 : -1) } })</script><style>p{}</style><iframe src="https://b.test/f"></iframe><script nonce=x>fetch("https://b.test/a?b").catch(() => {}); fetch("/away").catch(() => {}); document.body.append(Object.assign(new Image(), { src: "https://b.test/i.png" }))</script>`)
	}))
	defer s.Close()
	p, err := LoadWithOptions(t.Context(), s.URL, Options{Fetcher: fetch.New(), ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for range 20 {
		p.Tick()
		time.Sleep(10 * time.Millisecond)
	}
	if v, err := p.EvalV8(t.Context(), `seen.join(" ")`); err != nil || v != "https://b.test/a?b https://b.test "+s.URL+"/away" {
		t.Errorf("blockedURI: %v %v", v, err)
	}
	var l []string
	for _, c := range p.Console {
		l = append(l, c.Text)
	}
	got := strings.Join(l, "\n")
	const of = "' violates the following Content Security Policy directive: \""
	for _, want := range []string{
		"Connecting to 'https://b.test/a?b" + of + "connect-src 'self' a.test\". The action has been blocked.",
		"Fetch API cannot load https://b.test/a?b. Refused to connect because it violates the document's Content Security Policy.",
		"Loading the image 'https://b.test/i.png" + of + "default-src 'self'\". Note that 'img-src' was not explicitly set, so 'default-src' is used as a fallback. The action has been blocked.",
		"Framing 'https://b.test/f" + of + "default-src 'self'\". The request has been blocked. Note that 'frame-src' was not explicitly set, so 'default-src' is used as a fallback.",
		"Applying inline style violates the following Content Security Policy directive 'default-src 'self''. Either the 'unsafe-inline' keyword, a hash ('sha256-",
		"') is required to enable inline execution. Note also that 'style-src' was not explicitly set, so 'default-src' is used as a fallback. The action has been blocked.",
	} {
		if strings.Count(got, want) != 1 {
			t.Errorf("%d times %q in\n%s", strings.Count(got, want), want, got)
		}
	}
}
