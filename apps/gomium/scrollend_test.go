package gomium

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// What a page hears of scrolling, in Chromium 162's order: "scroll", then
// "scrollend"; and going back takes the window to where it was, after the page
// has put back what it showed.
func TestScrollEndAndBack(t *testing.T) {
	const html = `<!DOCTYPE html><style>body{margin:0}#a{height:5000px}#b{height:900px}#box{height:50px;overflow:auto}#box div{height:500px}</style>
<div id=box><div></div></div><main id=a></main><main id=b style="display:none"></main><script>
var L = []; window.out = "";
for (const k of ["scroll", "scrollend"]) {
	addEventListener(k, (e) => L.push(k + " " + scrollY + (e.bubbles ? " bubbles" : "")));
	box.addEventListener(k, (e) => L.push("box " + k + " " + box.scrollTop + (e.bubbles ? " bubbles" : "")));
}
const turn = () => new Promise((r) => setTimeout(r, 60));
onload = () => setTimeout(async () => {
	scrollTo(0, 3000); await turn();
	box.scrollTop = 40; await turn();
	history.pushState(null, "", "?b"); a.style.display = "none"; b.style.display = "";
	scrollTo(0, 0); await turn();
	addEventListener("popstate", () => { L.push("popstate"); a.style.display = ""; b.style.display = "none"; });
	history.back(); await turn();
	history.scrollRestoration = "manual"; history.pushState(null, "", "?c"); scrollTo(0, 7); await turn();
	history.back(); await turn();
	L.push("at " + scrollY + " " + history.scrollRestoration);
	window.out = L.join("\n");
}, 100);
</script>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, html)
	}))
	defer srv.Close()
	s, err := NewWebSession(t.Context(), &WebTermOptions{Width: 800, Height: 600, Scale: 1, Settle: time.Millisecond, AsyncImages: true, NoDB: true, Mode: "chromium162"}, WebTermEnv{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Open(t.Context(), srv.URL, true); err != nil {
		t.Fatal(err)
	}
	p := s.page
	const want = `scroll 3000 bubbles
scrollend 3000 bubbles
box scroll 40
box scrollend 40
scroll 0 bubbles
scrollend 0 bubbles
popstate
scroll 3000 bubbles
scrollend 3000 bubbles
scroll 7 bubbles
scrollend 7 bubbles
popstate
at 7 manual`
	got := ""
	for end := time.Now().Add(20 * time.Second); got == "" && time.Now().Before(end); s.Tick(t.Context(), 5*time.Millisecond) {
		if got, err = p.EvalV8(t.Context(), "window.out"); err != nil {
			t.Fatal(err)
		}
	}
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}

	// What the user scrolls has ended when it is still for a moment.
	if _, err := p.EvalV8(t.Context(), `L.length = 0; ""`); err != nil {
		t.Fatal(err)
	}
	p.ScrollTo(0, 100)
	p.Tick()
	p.ScrollTo(0, 200)
	p.Tick()
	for start := time.Now(); time.Since(start) < 300*time.Millisecond; s.Tick(t.Context(), 5*time.Millisecond) {
	}
	if got, _ = p.EvalV8(t.Context(), `L.join()`); got != "scroll 100 bubbles,scroll 200 bubbles,scrollend 200 bubbles" {
		t.Errorf("the user's scrolling: %s", got)
	}
}
