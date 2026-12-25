package content

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// The header Link as link_header.cc reads it.
func TestLinkHeader(t *testing.T) {
	base, _ := url.Parse("https://a.test/dir/page")
	for in, want := range map[string]string{
		`</x,y;z.css>; rel=preload; as=STYLE, <b.js>;rel="PRELOAD prefetch"; as="script"`: "preload style https://a.test/x,y;z.css|preload script https://a.test/dir/b.js",
		`<https://b.test>; rel=preconnect; crossorigin`:                                   "preconnect  https://b.test",
		`<a>; rel=preload; as=font; anchor="#x"`:                                          "",
		`<a>; rel=stylesheet, <b>; rel=next`:                                              "",
		`<a>; rel=preload; as`:                                                            "",
		`<a>; rel=preload; as=image; thing; other="a, \"b; c"`:                            "preload image https://a.test/dir/a",
		`</dir/page>; rel=preload; as=fetch`:                                              "", // itself
		`<a>; rel=prefetch; rel=preload;`:                                                 "prefetch  https://a.test/dir/a",
		`a; rel=preload, <>; rel=preload, <c`:                                             "",
	} {
		var got []string
		for _, n := range headerLinks(http.Header{"Link": {in}}, base) {
			got = append(got, n.Get("rel")+" "+n.Get("as")+" "+n.Get("href"))
		}
		if g := strings.Join(got, "|"); g != want {
			t.Errorf("%s: got %q, want %q", in, g, want)
		}
	}
}

// What a link or the header preloads is asked for once, though the server lets
// nobody keep it, if the script asks in the same way. Chromium 162 makes the same
// requests of such a page and says the same.
func TestPreloadedDataIsUsed(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.URL.Path+" "+r.Header.Get("Sec-Fetch-Dest")+" "+r.Header.Get("Sec-Fetch-Mode")]++
		mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		if strings.HasSuffix(r.URL.Path, ".js") {
			w.Header().Set("Content-Type", "text/javascript")
		}
		if r.URL.Path != "/" {
			_, _ = w.Write([]byte("1"))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Header().Add("Link", `</head.json>; rel=preload; as=fetch; crossorigin, </unlike.js>; rel=preload; as=script; type="text/none"`)
		w.Header().Add("Link", `</wide.json>; rel=preload; as=fetch; media="(min-width: 9000px)", </mod.js>; rel=modulepreload`)
		_, _ = w.Write([]byte(`<!doctype html><link rel=preload as=fetch href=/own.json crossorigin><link rel=preload as=fetch href=/plain.json><link rel=preload as=track href=/t.vtt><script>
			let said = "";
			(async () => {
				for (const u of ["/head.json", "/own.json", "/plain.json", "/own.json"]) said += await (await fetch(u)).text();
				const l = document.createElement("link"); l.rel = "preload"; l.as = "fetch"; l.crossOrigin = ""; l.href = "/late.json";
				l.onload = async () => { said += await (await fetch("/late.json")).text() + " late"; }; document.head.append(l);
			})();</script>`))
	}))
	defer srv.Close()
	f := fetch.New()
	p, err := Load(t.Context(), srv.URL+"/", f)
	if err != nil {
		t.Fatal(err)
	}
	_ = p.Runtime.Settle(t.Context(), 200*time.Millisecond, 5*time.Second)
	evals(t, p, [][2]string{{`said`, "11111 late"}})
	mu.Lock()
	defer mu.Unlock()
	for what, want := range map[string]int{"/head.json empty cors": 1, "/own.json empty cors": 2, "/plain.json empty no-cors": 1, "/plain.json empty cors": 1,
		"/late.json empty cors": 1, "/t.vtt track no-cors": 1, "/mod.js script cors": 1, "/unlike.js script no-cors": 0, "/wide.json empty cors": 0} {
		if asked[what] != want {
			t.Errorf("%s: asked for %d times, want %d", what, asked[what], want)
		}
	}
	var told []string
	for _, l := range p.Console {
		told = append(told, l.Text)
	}
	for _, want := range []string{"<link rel=preload> has an unsupported `type` value",
		"A preload for '" + srv.URL + "/plain.json' is found, but is not used because the request credentials mode does not match. Consider taking a look at crossorigin attribute."} {
		if !slices.Contains(told, want) {
			t.Errorf("the console doesn't say %q: %q", want, told)
		}
	}
}
