package gomiumgio

import (
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/fetch"
)

func (b *browser) text(want string) {
	b.t.Helper()
	got := ""
	if !b.wait(10*time.Second, func() bool {
		w := b.win.tab()
		w.takeBack(-1)
		if w.loading || w.web.page == nil {
			return false
		}
		if n := w.web.page.Doc.First("div"); n != nil {
			got = strings.Join(strings.Fields(n.TextContent()), " ")
		}
		return strings.Contains(got, want)
	}) {
		b.t.Fatalf("no %q, but %q, error %v", want, got, b.win.tab().err)
	}
}

func hangUp(w http.ResponseWriter, _ *http.Request) {
	if c, _, err := http.NewResponseController(w).Hijack(); err == nil {
		_ = c.Close()
	}
}

func TestErrorPage(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	nobody := "http://" + l.Addr().String() + "/x"
	_ = l.Close()
	s := newWebSite(t)
	s.at("app.test/empty", hangUp)
	s.at("app.test/round", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/round", http.StatusFound) })
	s.at("app.test/gone", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) })
	s.at("app.test/tea", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(418) })
	s.at("app.test/said", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(404)
		_, _ = w.Write([]byte("<title>The site's own</title><body><div>Not here"))
	})
	for _, c := range []struct{ at, title, text string }{
		{nobody, "127.0.0.1", "This site can’t be reached 127.0.0.1 refused to connect. Try:Checking the connectionChecking the proxy and the firewall ERR_CONNECTION_REFUSED"},
		{"http://app.test/empty", "app.test", "This page isn’t working app.test didn’t send any data. ERR_EMPTY_RESPONSE Reload"},
		{"https://app.test/round", "app.test", "This page isn’t working app.test redirected you too many times. Try deleting your cookies. ERR_TOO_MANY_REDIRECTS"},
		{"https://app.test/gone", "app.test", "This app.test page can’t be found No webpage was found for the web address: https://app.test/gone HTTP ERROR 404"},
		{"https://app.test/tea", "app.test", "This page isn’t working If the problem continues, contact the site owner. HTTP ERROR 418"},
		{"https://app.test/said", "The site's own", "Not here"},
		{"http://app.test:25/", "app.test", "might be temporarily down or it may have moved permanently to a new web address. ERR_UNSAFE_PORT"},
		{"chrome://nothing", "chrome://nothing", "The webpage at chrome://nothing might be temporarily down or it may have moved permanently to a new web address. ERR_INVALID_URL"},
		{"file:///C:/no/such/file.html", "file:///C:/no/such/file.html", "Your file couldn’t be accessed It may have been moved, edited, or deleted. ERR_FILE_NOT_FOUND"},
		{"https://unknown.test/", "Privacy error", "NET::ERR_CERT_AUTHORITY_INVALIDThis server could not prove that it is unknown.test; its security certificate is not trusted by"},
		{"https://expired.test/", "Privacy error", "its security certificate expired in the last day. This may be"},
		{"https://wrong.test/", "Privacy error", "its security certificate is from someone-else.test. This may be"},
	} {
		t.Run(c.at, func(t *testing.T) {
			var b *browser
			if c.at == nobody {
				b = s.window(t, Options{Fetcher: fetch.New()}, c.at)
			} else {
				b = s.open(t, s.profile(), c.at)
			}
			b.title(c.title)
			b.text(c.text)
			if got := b.win.tab().currentURL(); got != c.at {
				t.Errorf("at %s", got)
			}
			if len(b.win.recentHistory()) > 0 && c.text != "Not here" {
				t.Errorf("history: %v", b.win.recentHistory())
			}
		})
	}
}

// The buttons of the error pages.
func TestErrorPageButtons(t *testing.T) {
	waitLikeTheWindow(t)
	s := newWebSite(t)
	s.page("app.test/", `<title>Start</title><a id=a href="http://app.test/flaky">on</a><a id=b href="https://unknown.test/">off</a>`)
	s.at("app.test/flaky", hangUp)
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("Start")
	b.click("a")
	b.title("app.test")
	s.page("app.test/flaky", "<title>Works again</title>")
	b.click("reload-button")
	b.title("Works again")
	if n := len(b.win.tab().history); n != 2 {
		t.Errorf("%d entries in the history", n)
	}
	b.win.tab().navigate("https://app.test/", true)
	b.title("Start")
	b.click("b")
	b.title("Privacy error")
	b.click("details-button")
	b.has("details")
	b.click("details-button")
	b.wait(300*time.Millisecond, func() bool { return false })
	if n := b.win.tab().web.page.Doc.ByID("details-button"); n.TextContent() != "Advanced" {
		t.Errorf("closed, the button says %q", n.TextContent())
	}
	b.click("back-button")
	b.title("Start")

	b = s.open(t, s.profile(), "https://unknown.test/")
	b.title("Privacy error")
	b.click("back-button")
	b.title("New Tab")
}

// Nothing of the address is markup of the page, and the site's own pages, whose
// window it may be in, can't reach into it.
func TestErrorPageApart(t *testing.T) {
	page := errorPageHTML(`https://app.test/<script>alert(1)</script>"'`, &fetch.StatusError{Status: 404}, false, false, true, time.Now())
	if strings.Contains(page, "<script>alert") {
		t.Error("the address is markup")
	}
	s := newWebSite(t)
	s.page("app.test/", `<title>Start</title><button id=go>Go</button><script>
		go.onclick = () => {
			const w = open("/gone");
			setInterval(() => { try { if (w.document.URL === "about:blank") return; document.title = "reached " + w.document.URL; } catch (e) { document.title = e.name; } }, 20);
		};</script>`)
	s.at("app.test/gone", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) })
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("Start")
	b.click("go")
	b.tabs(2)
	if !b.wait(5*time.Second, func() bool { return b.win.tabs[0].title() == "SecurityError" }) {
		t.Errorf("the opener's title is %q", b.win.tabs[0].title())
	}
}
