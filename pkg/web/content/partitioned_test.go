package content

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"godeep/pkg/web/fetch"
)

// A Partitioned cookie belongs to the site in the address bar as well as to
// the host that set it: a widget has one session in each site that embeds it,
// and another in a tab of its own.
func TestPartitionedCookies(t *testing.T) {
	var mu sync.Mutex
	got := map[string]string{} // request → cookies it brought
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie := r.Header.Get("Cookie")
		mu.Lock()
		got[r.Host+r.URL.RequestURI()] = cookie
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/embed": // a page that shows the widget
			fmt.Fprintf(w, `<!doctype html><title>x</title><iframe src="https://widget.test/frame?%s"></iframe>`, r.URL.RawQuery)
		case "/frame":
			if !strings.Contains(cookie, "sid=") {
				w.Header().Add("Set-Cookie", "sid="+r.URL.RawQuery+"; Path=/; Secure; HttpOnly; SameSite=None; Partitioned")
			}
			fmt.Fprintf(w, `<!doctype html><script>
				document.cookie = "js=%[1]s; Path=/; Secure; SameSite=None; Partitioned";
				fetch("/api?%[1]s&" + encodeURIComponent(document.cookie))</script>`, r.URL.RawQuery)
		case "/nested": // the widget, showing a page of the site that embeds it
			fmt.Fprintf(w, `<!doctype html><iframe src="https://shop.test/inner"></iframe>`)
		case "/own":
			w.Header().Add("Set-Cookie", "own=1; Path=/; Secure; SameSite=None; Partitioned")
			fmt.Fprint(w, `<!doctype html><title>x</title><iframe src="https://widget.test/nested"></iframe>
				<iframe src="/inner?direct"></iframe>`)
		default:
			fmt.Fprint(w, `<!doctype html><title>x</title>`)
		}
	}))
	defer srv.Close()
	f := fetch.New()
	defer f.Close()
	f.Client = &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}}
	visit := func(url string) {
		t.Helper()
		p, err := Load(t.Context(), url, f)
		if err != nil {
			t.Fatal(err)
		}
		p.Close()
	}
	check := func(request, want string) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if cookies, ok := got[request]; !ok {
			t.Errorf("%s was never asked for; asked for %v", request, got)
		} else if cookies != want {
			t.Errorf("%s came with cookies %q, want %q", request, cookies, want)
		}
	}
	visit("https://shop.test/embed?shop1")
	check("widget.test/frame?shop1", "")
	check("widget.test/api?shop1&js%3Dshop1", "sid=shop1; js=shop1")
	visit("https://www.shop.test/embed?shop2") // the same site
	check("widget.test/frame?shop2", "sid=shop1; js=shop1")
	visit("https://news.test/embed?news")
	check("widget.test/frame?news", "")
	check("widget.test/api?news&js%3Dnews", "sid=news; js=news")
	visit("https://widget.test/frame?tab")
	check("widget.test/frame?tab", "")
	visit("https://widget.test/frame?tab2")
	check("widget.test/frame?tab2", "sid=tab; js=tab")

	// A page of the site itself, but inside another site's frame, is not
	// given what the site keeps for its own pages.
	visit("https://shop.test/own")
	visit("https://shop.test/own")
	check("shop.test/own", "own=1")
	check("shop.test/inner?direct", "own=1")
	check("shop.test/inner", "")
}
