package gomiumgio

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// cookiesOf is the cookies that came with the last request like prefix.
func (s *webSite) cookiesOf(prefix string) string {
	all := s.asked(prefix)
	if len(all) == 0 {
		return "not asked"
	}
	last := all[len(all)-1]
	return strings.TrimSuffix(last[strings.IndexByte(last, '[')+1:], "]")
}

// Which cookies a site may set, and which go where.
func TestSecurityCookies(t *testing.T) {
	s := newWebSite(t)
	set := func(cookies ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Access-Control-Allow-Origin", "https://app.test")
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			for _, c := range cookies {
				w.Header().Add("Set-Cookie", c)
			}
			_, _ = io.WriteString(w, `<!doctype html><title>set</title>`)
		}
	}
	page := func(where, body string) { s.page(where, `<!doctype html><title>page</title>`+body) }
	s.at("bank.test/in", set("strict=1; SameSite=Strict; Secure", "lax=1; SameSite=Lax; Secure", "plain=1; Secure", "none=1; SameSite=None; Secure", "hidden=1; HttpOnly; SameSite=None; Secure"))
	s.at("bank.test/", set())
	s.at("app.test/bad", set("a=1; Domain=test", "b=1; Domain=bank.test", "__Host-c=1; Path=/", "__Host-d=1; Secure; Path=/; Domain=app.test",
		"__Host-e=1; Secure; Path=/x", "__Secure-f=1", "__HOST-g=1; Secure", "h=1; SameSite=None", "i=1; Partitioned", "j="+strings.Repeat("x", 5000),
		"__Host-ok=1; Secure; Path=/", "good=1; Domain=app.test"))
	s.at("evil.co.uk/", set("k=1; Domain=co.uk; Path=/", "own=1; Path=/"))
	s.at("shop.co.uk/", set())
	s.at("bank.test/widget", set("w-lax=1; Path=/", "w-none=1; Path=/; SameSite=None; Secure", "w-part=1; Path=/; SameSite=None; Secure; Partitioned"))
	page("bank.test/frame", `<script>document.cookie = "from-frame=1; path=/"; document.cookie = "from-frame2=1; path=/; SameSite=None; Secure"; parent.postMessage(document.cookie, "*")</script>`)
	page("app.test/", `<a id=link href="https://bank.test/">go</a> <form method=post action="https://bank.test/"><button id=post>Send</button></form>
		<img src="https://bank.test/pic.png">`)
	page("app.test/framed", `<script>onmessage = (e) => document.title = "frame sees " + e.data</script><iframe src="https://bank.test/frame"></iframe>`)
	page("app.test/ask", `<script>fetch("https://bank.test/widget", { credentials: "include" }).then(() => document.title = "asked")</script>`)
	page("bank.test/mine", `<script>document.title = "mine " + document.cookie</script>`)
	page("app.test/mine", `<script>document.title = "mine " + document.cookie</script>`)

	b := s.open(t, s.profile(), "https://bank.test/in")
	b.title("set")
	go1 := func(to, title string) {
		t.Helper()
		w := b.win.tab()
		was := w.web.page
		w.navigate(to, true)
		b.wait(10*time.Second, func() bool { return !w.loading && w.web.page != was }) // the last one may have the same title
		b.title(title)
	}
	sees := func(prefix, want string) {
		t.Helper()
		if got := s.cookiesOf(prefix); got != want {
			t.Errorf("%s had cookies %q, want %q", prefix, got, want)
		}
	}
	const all = "strict=1; lax=1; plain=1; none=1; hidden=1" // in the order they were made
	go1("https://bank.test/", "set")
	sees("GET https://bank.test/ ", all)
	go1("https://bank.test/mine", "mine strict=1; lax=1; plain=1; none=1")
	go1("https://app.test/", "page")
	b.wait(2*time.Second, func() bool { return len(s.asked("GET https://bank.test/pic.png")) > 0 })
	sees("GET https://bank.test/pic.png", "none=1; hidden=1")
	b.click("link")
	b.title("set")
	sees("GET https://bank.test/ ", "lax=1; plain=1; none=1; hidden=1")
	go1("https://app.test/", "page")
	b.click("post")
	b.title("set")
	sees("POST https://bank.test/ ", "plain=1; none=1; hidden=1") // plain: it is new

	go1("https://app.test/framed", "frame sees none=1; from-frame2=1")
	go1("https://app.test/ask", "asked")
	go1("https://bank.test/mine", "mine strict=1; lax=1; plain=1; none=1; from-frame2=1; w-none=1")

	go1("https://app.test/bad", "set")
	go1("https://app.test/mine", "mine __Host-ok=1; good=1")
	go1("https://evil.co.uk/", "set")
	go1("https://shop.co.uk/", "set")
	sees("GET https://shop.co.uk/ ", "")
	go1("https://evil.co.uk/", "set")
	sees("GET https://evil.co.uk/ ", "own=1")

	// What came over TLS isn't for http, nor for http to replace.
	s.at("app.test/plain", set("__Host-ok=2; Path=/", "good=2; Domain=app.test; Path=/", "s=1; Secure; Path=/", "tls=2; Path=/"))
	s.at("app.test/tls", set("tls=1; Secure; Path=/"))
	go1("https://app.test/tls", "set")
	go1("http://app.test/plain", "set")
	go1("https://app.test/mine", "mine __Host-ok=1; tls=1; good=2") // with its new value good is the newest
	go1("http://app.test/mine", "mine good=2")
}
