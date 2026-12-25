package content

import (
	"image"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// The pictures of style sheets are loaded once what they are for is shown, as in
// Chromium 162.
func TestPicturesOfUnshown(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := strings.CutSuffix(r.URL.Path, ".svg"); ok {
			mu.Lock()
			asked = append(asked, name[1:])
			mu.Unlock()
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>`))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><style>.n { display: none }
#a { background: url(a.svg) } #b { background: url(b.svg) } #c { background: url(c.svg) } #d { background: url(d.svg) }
#e { mask-image: url(e.svg) } #f::before { content: ""; background: url(f.svg) } #g { border-image: url(g.svg) 1 } #h { background: url(h.svg) }
.i { background: url(i.svg) } #j { background: url(j.svg) } #k::after { display: none; content: ""; background: url(k.svg) } #l { background: url(l.svg) }
</style><body><div id=a class=n>x</div><div id=box class=n><p><b id=b>x</b></p></div><div style="visibility:hidden"><div id=c>x</div></div>
<details><summary>s</summary><div id=d>x</div></details><div class=n><i id=e></i><i id=f></i></div><i id=g class=n></i><div id=h></div>
<div class=n><i class=i>x</i></div><i class=i>x</i><div id=host><template shadowrootmode=open><p>x</p></template><i id=j>x</i></div><i id=k></i><div style="content-visibility:hidden"><i id=l>x</i></div><script></script>`))
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New(), AsyncImages: true, OnUpdate: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	check := func(does, want string) {
		t.Helper()
		if does != "" {
			evals(t, p, [][2]string{{does + "; 1", "1"}})
		}
		var got string
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			p.Tick()
			p.RefreshStyles()
			mu.Lock()
			is := slices.Clone(asked)
			mu.Unlock()
			slices.Sort(is)
			if got = strings.Join(is, ""); len(got) > len(want) || got == want && time.Until(end) < 4700*time.Millisecond {
				break
			}
		}
		if got != want {
			t.Errorf("after %q: loaded %s, want %s", does, got, want)
		}
	}
	check("", "cdhi")
	check(`getComputedStyle(b).backgroundImage`, "cdhi")
	check(`box.className = ""`, "bcdhi")
	check(`f.parentNode.className = ""`, "bcdefhi")
	check(`document.body.append(a, g)`, "bcdefhi")
	check(`a.className = g.className = ""`, "abcdefghi")
	check(`host.shadowRoot.innerHTML = "<slot></slot>"`, "abcdefghij")
}

// A frame that has no box loads its pictures and frames, but the pictures of its
// styles and its fonts only once it has one, as in Chromium 162.
func TestFilesOfUnshownFrames(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]bool{}
	inner := `<style>@font-face { font-family: F; src: url(font) } div { background: url(back); font-family: F }</style><div>x</div><img src=img>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.URL.Path] = true
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`<!doctype html><iframe id=f src="/a/" style="display:none"></iframe><iframe src="/c/" style="visibility:hidden"></iframe>`))
		case "/a/":
			_, _ = w.Write([]byte(inner + `<iframe src="/b/"></iframe>`))
		case "/b/", "/c/":
			_, _ = w.Write([]byte(inner))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New(), AsyncImages: true, OnUpdate: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	dst := image.NewNRGBA(image.Rect(0, 0, 800, 600))
	look := func(long time.Duration) string {
		for end := time.Now().Add(long); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			p.Tick()
			p.RenderViewport(dst, 1, nil)
		}
		mu.Lock()
		defer mu.Unlock()
		var got []string
		for _, name := range []string{"/a/img", "/a/back", "/a/font", "/b/img", "/b/back", "/b/font", "/c/img", "/c/back", "/c/font"} {
			if asked[name] {
				got = append(got, name)
			}
		}
		return strings.Join(got, " ")
	}
	if got, want := look(time.Second), "/a/img /b/img /c/img /c/back /c/font"; got != want {
		t.Errorf("while it isn't shown: loaded %s, want %s", got, want)
	}
	evals(t, p, [][2]string{{`f.style.display = ""; 1`, "1"}})
	if got, want := look(time.Second), "/a/img /a/back /a/font /b/img /b/back /b/font /c/img /c/back /c/font"; got != want {
		t.Errorf("once it is shown: loaded %s, want %s", got, want)
	}
}
