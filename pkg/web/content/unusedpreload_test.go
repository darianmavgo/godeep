package content

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// The console says some seconds after the load which files of links with rel=preload
// nothing has asked for in the same way, and says nothing of those that are used.
func TestUnusedPreloads(t *testing.T) {
	const gif = "GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer := func(kind, body string) {
			w.Header().Set("Content-Type", kind)
			_, _ = w.Write([]byte(body))
		}
		switch {
		case strings.HasSuffix(r.URL.Path, ".js"):
			answer("text/javascript", "var ran = 1")
		case strings.HasSuffix(r.URL.Path, ".css"):
			answer("text/css", "body { background: url(back.gif) }")
		case strings.HasSuffix(r.URL.Path, ".gif"):
			answer("image/gif", gif)
		case strings.HasSuffix(r.URL.Path, ".json"):
			answer("application/json", "1")
		case strings.HasSuffix(r.URL.Path, ".woff2"):
			answer("font/woff2", "not one")
		case r.URL.Path == "/plain":
			answer("text/html", `<!doctype html><link rel=preload as=script href=never.js>`)
		default:
			answer("text/html", `<!doctype html>
				<link rel=preload as=script href=used.js><link rel=preload as=script href=never.js><link rel=preload as=script href=late.js>
				<link rel=preload as=style href=used.css><link rel=preload as=style href=never.css>
				<link rel=preload as=image href=used.gif><link rel=preload as=image href=back.gif><link rel=preload as=image href=never.gif>
				<link rel=preload as=fetch href=used.json crossorigin><link rel=preload as=fetch href=never.json crossorigin><link rel=preload as=fetch href=sync.json crossorigin>
				<link rel=preload as=font href=used.woff2 crossorigin><link rel=preload as=font href=never.woff2 crossorigin>
				<link rel=preload as=image href=late.gif>
				<link rel=stylesheet href=used.css><style>@font-face { font-family: f; src: url(used.woff2) } p { font-family: f }</style>
				<p>text<img src=used.gif><script src=used.js></script>
				<script>fetch("used.json"); setTimeout(() => { document.body.offsetWidth; new Image().src = "late.gif"; const s = document.createElement("script"); s.src = "late.js"; document.body.append(s) }, 300)</script>`)
		}
	}))
	defer srv.Close()
	for page, want := range map[string][]string{
		"/":      {"never.css", "never.gif", "never.js", "never.json", "never.woff2", "sync.json"},
		"/plain": {"never.js"},
	} {
		p, err := Load(t.Context(), srv.URL+page, fetch.New())
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for end := time.Now().Add(unusedAfter + 10*time.Second); len(got) < len(want) && time.Now().Before(end); {
			if p.Runtime != nil {
				_ = p.Runtime.Settle(t.Context(), 100*time.Millisecond, 5*time.Second)
			}
			time.Sleep(100 * time.Millisecond)
			notes, _, stop := p.WatchNotes(func(ConsoleEntry) {})
			stop()
			got = nil
			for _, l := range notes {
				if rest, ok := strings.CutPrefix(l.Text, "The resource "+srv.URL+"/"); ok && strings.Contains(rest, " was preloaded using link preload but not used within a few seconds from the window's load event.") {
					name, _, _ := strings.Cut(rest, " ")
					got = append(got, name)
				}
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: unused are %q, want %q", page, got, want)
		}
	}
}
