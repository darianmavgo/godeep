package fetch

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// A page's requests have the hints that the site in the address bar asked for,
// and other sites get them only by the page's permissions policy.
func TestHintsOfDocuments(t *testing.T) {
	var got http.Header
	asked := "DPR, Viewport-Width, Device-Memory, Sec-CH-UA-Arch, Sec-CH-Prefers-Color-Scheme"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header
		w.Header().Set("Accept-CH", asked)
		w.Header().Set("Access-Control-Allow-Origin", "*")
	}))
	defer srv.Close()
	page := srv.URL
	other := strings.Replace(page, "127.0.0.1", "localhost", 1)
	f := New()
	screen := Screen{Width: 1262, Height: 700, Ratio: 1.25, Dark: true}
	told := func() string {
		var out []string
		for _, h := range allHints {
			if v := got.Get(h.name); v != "" && !lowEntropy(strings.ToLower(h.name)) {
				out = append(out, strings.ToLower(h.name)+"="+v)
			}
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	all := `device-memory=` + f.Mode().Get("navigator.device_memory") + ` dpr=1.25 sec-ch-prefers-color-scheme=dark sec-ch-ua-arch="x86" viewport-width=1262`

	// What isn't the page in the address bar can't ask.
	_, _ = f.Do(t.Context(), Request{Method: "GET", URL: page, Mode: "no-cors", Dest: "image", InitiatorOrigin: page})
	tab := WithScreen(t.Context(), screen)
	_, _ = f.Do(tab, Request{Method: "GET", URL: page})
	if told() != "" {
		t.Errorf("the first visit has %s", told())
	}
	_, _ = f.Do(tab, Request{Method: "GET", URL: page})
	if told() != all {
		t.Errorf("the second visit has %s, want %s", told(), all)
	}

	at, _ := url.Parse(page)
	image := func(to string) Request {
		return Request{Method: "GET", URL: to, Mode: "no-cors", Dest: "image", InitiatorOrigin: page}
	}
	frame := func(allow string) Request {
		return Request{Method: "GET", URL: other, Mode: "navigate", Dest: "iframe", InitiatorOrigin: page, FrameAllow: allow}
	}
	for _, c := range []struct {
		policy string
		req    Request
		want   string
	}{
		{"", image(page), all},
		{"", image(other), ""},
		{`ch-dpr=(self "` + other + `"), ch-ua-arch=*`, image(other), `dpr=1.25 sec-ch-ua-arch="x86"`},
		{`ch-dpr=("` + other + `"), ch-viewport-width=(), ch-device-memory=()`, image(page), `sec-ch-prefers-color-scheme=dark sec-ch-ua-arch="x86"`},
		{"", frame(""), ""},
		{"", frame("fullscreen; ch-dpr; ch-ua-arch 'self'"), "dpr=1.25"},
		{"ch-viewport-width=*", frame("ch-dpr " + other), "dpr=1.25 viewport-width=1262"},
	} {
		ctx, _ := f.WithDocumentHints(t.Context(), at, http.Header{"Permissions-Policy": {c.policy}}, false, "", screen)
		_, _ = f.Do(ctx, c.req)
		if told() != c.want {
			t.Errorf("policy %q, %s to %s: %s, want %s", c.policy, c.req.Dest, c.req.URL, told(), c.want)
		}
		if got.Get("Sec-Ch-Ua") == "" {
			t.Errorf("policy %q: the brands are missing", c.policy)
		}
		_, _ = f.Do(WithWorker(ctx), Request{Method: "GET", URL: page, Mode: "cors", InitiatorOrigin: page})
		if told() != "" {
			t.Errorf("a worker tells %s", told())
		}
	}

	// A frame of another site tells its own site what the page lets it.
	ctx, _ := f.WithDocumentHints(t.Context(), at, http.Header{}, false, "", screen)
	in, _ := url.Parse(other)
	ctx, asker := f.WithDocumentHints(ctx, in, http.Header{}, true, "ch-viewport-width", Screen{Width: 300, Ratio: 1})
	_, _ = f.Do(ctx, Request{Method: "GET", URL: other, Mode: "no-cors", Dest: "image", InitiatorOrigin: other})
	if told() != "viewport-width=300" {
		t.Errorf("the frame has %s", told())
	}
	asker.SetScreen(Screen{Width: 400, Ratio: 1})
	_, _ = f.Do(ctx, Request{Method: "GET", URL: other, Mode: "no-cors", Dest: "image", InitiatorOrigin: other})
	if told() != "viewport-width=400" {
		t.Errorf("the frame has %s after it grew", told())
	}

	// Gomium's own name goes without any, and what isn't a list of names is no answer.
	name := f.GetUserAgent()
	f.SetUserAgent("gomium")
	_, _ = f.Do(tab, Request{Method: "GET", URL: page})
	if told() != "" || got.Get("Sec-Ch-Ua") != "" {
		t.Errorf("with its own name it tells %s", told())
	}
	f.SetUserAgent(name)
	for _, c := range []struct{ asked, want string }{{`"DPR"`, all}, {"DPR;x=1, made-up", "dpr=1.25"}, {"", ""}} {
		asked = c.asked
		_, _ = f.Do(tab, Request{Method: "GET", URL: page})
		_, _ = f.Do(tab, Request{Method: "GET", URL: page})
		if told() != c.want {
			t.Errorf("after Accept-CH: %s it tells %s, want %s", c.asked, told(), c.want)
		}
	}
}
