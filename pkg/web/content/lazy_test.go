package content

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// Which lazy pictures and frames load is as in a running Chromium 162, in a
// window of 800 by 600 with a fast connection.
func TestLazyLoading(t *testing.T) {
	const page = `<!doctype html><body style="margin:0"><style>img{width:10px;height:10px} .a{position:absolute}</style>
<img loading=lazy src="/i?top"><img loading=lazy src="/i?none" style="display:none"><img loading=lazy src="/i?hidden" style="visibility:hidden">
<img class=a loading=lazy src="/i?below" style="top:1840px"><img class=a id=far loading=lazy src="/i?far" style="top:1860px">
<img class=a loading=lazy src="/i?right" style="top:0;left:1415px"><img class=a loading=lazy src="/i?farright" style="top:0;left:1435px">
<div class=a style="top:100px;width:200px;height:20px;overflow:auto"><div style="position:relative;width:9000px;height:10px">
<img class=a loading=lazy src="/i?scrolled" style="left:810px"><img class=a loading=lazy src="/i?farscrolled" style="left:900px"></div></div>
<div class=a style="width:9px;height:0;overflow:clip"><img loading=lazy src="/i?clipped"></div>
<img loading=lazy sizes="auto, 100vw" srcset="/i?w100 100w, /i?w300 300w, /i?w900 900w" style="width:250px">
<iframe class=a loading=lazy src="/f?below" style="top:3090px"></iframe><iframe class=a loading=lazy src="/f?far" style="top:3110px"></iframe>
<iframe class=a src="/g?same" style="top:500px;border:0;height:200px"></iframe><iframe class=a src="http://other.test:PORT/g?other" style="top:500px;border:0;height:200px"></iframe>
<img class=a id=eager loading=lazy src="/i?eager" style="top:9000px"><img class=a id=unset loading=lazy src="/i?unset" style="top:9000px">
<img class=a loading=lazy src="/i?late" style="top:15000px"><div class=a style="top:20000px;height:1px;width:1px"></div>
<script>const i = new Image(); i.loading = "lazy"; i.src = "/i?detached"; const loaded = [];
for (const m of document.images) m.onload = () => loaded.push(m.src.split("?")[1]);
let atLoad; onload = () => { atLoad = far.complete + far.currentSrc; };</script>`
	const inner = `<!doctype html><body style="margin:0"><style>img{position:absolute;width:10px;height:10px}</style><img loading=lazy src="/i?WHO-seen"><img loading=lazy src="/i?WHO-below" style="top:195px"><img loading=lazy src="/i?WHO-far" style="top:3000px">`
	var mu sync.Mutex
	var asked []string
	port := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if r.URL.RawQuery != "" && r.URL.Path != "/g" {
			asked = append(asked, r.URL.Path[1:]+"?"+r.URL.RawQuery)
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(strings.ReplaceAll(page, "PORT", port)))
		case "/g":
			_, _ = w.Write([]byte(strings.ReplaceAll(inner, "WHO", r.URL.RawQuery)))
		case "/i":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`))
		}
	}))
	defer srv.Close()
	at := srv.Listener.Addr().String()
	_, port, _ = net.SplitHostPort(at)
	f := fetch.New()
	f.Client, f.Dial = nil, func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp4", at)
	}
	p, err := LoadWithOptions(t.Context(), "http://lazy.test:"+port+"/", Options{Fetcher: f, WallClock: true, ViewportWidth: 800, ViewportHeight: 600, AsyncImages: true, OnUpdate: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	want := strings.Fields("f?below i?below i?hidden i?other-seen i?right i?same-below i?same-seen i?scrolled i?top i?w300")
	check := func(when string) {
		t.Helper()
		var got []string
		for end := time.Now().Add(15 * time.Second); ; time.Sleep(2 * time.Millisecond) {
			p.LayoutBox(800, nil)
			p.Tick()
			mu.Lock()
			got = slices.Sorted(slices.Values(asked))
			mu.Unlock()
			if len(got) >= len(want) || time.Now().After(end) {
				break
			}
		}
		for range 60 { // nothing else may come
			p.LayoutBox(800, nil)
			p.Tick()
			time.Sleep(2 * time.Millisecond)
		}
		mu.Lock()
		got = slices.Sorted(slices.Values(asked))
		mu.Unlock()
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s:\n%v\nwant\n%v", when, got, want)
		}
	}
	check("at first")
	if got, err := p.EvalV8(t.Context(), `atLoad`); got != "false" || err != nil {
		t.Errorf("at load: %q, %v", got, err)
	}
	if _, err := p.EvalV8(t.Context(), `eager.loading = "eager"; unset.removeAttribute("loading"); 0`); err != nil {
		t.Fatal(err)
	}
	want = append(want, "i?eager", "i?unset")
	check("no longer lazy")
	p.ScrollTo(0, 14000)
	want = append(want, "i?late")
	check("scrolled")
	if got, _ := p.EvalV8(t.Context(), `loaded.includes("late") + " " + loaded.includes("far")`); got != "true false" {
		t.Errorf("load events: %s", got)
	}
}
