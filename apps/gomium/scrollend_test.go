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

// A frame that comes back to another page is scrolled to where it was, and to
// nothing if that page's script does it itself: Chromium 162's answers.
func TestFrameComesBackScrolled(t *testing.T) {
	const html = `<!DOCTYPE html><iframe id=f style="width:300px;height:200px"></iframe><script>
if (top !== self) document.write("<p style=height:3000px>text<p id=k>end<p style=height:1000px>");
else {
	const L = [], w = () => f.contentWindow, load = (go) => new Promise((r) => { f.onload = () => setTimeout(r, 200); go(); });
	const at = (s) => L.push(s + " " + w().location.search + w().location.hash + " " + w().scrollY + " " + w().history.scrollRestoration);
	onload = async () => {
		await load(() => { f.src = "?1"; });
		w().scrollTo(0, 700); at("first");
		await load(() => { f.src = "?2#k"; }); at("second");
		w().history.scrollRestoration = "manual";
		await load(() => { f.src = "?3"; }); at("third");
		await load(() => { history.back(); }); at("back");
		await load(() => { history.back(); }); at("back");
		window.out = L.join("\n");
	};
}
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
	got := ""
	for end := time.Now().Add(20 * time.Second); got == "" && time.Now().Before(end); s.Tick(t.Context(), 5*time.Millisecond) {
		if got, err = s.page.EvalV8(t.Context(), `window.out || ""`); err != nil {
			t.Fatal(err)
		}
	}
	const want = `first ?1 700 auto
second ?2#k 3248 auto
third ?3 0 auto
back ?2#k 0 manual
back ?1 700 auto`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// Smooth scrolling as Chromium 162 has it: that a script, a link or
// scroll-behavior asks for, what the page hears of it, and what comes of the promises.
func TestSmoothScroll(t *testing.T) {
	got := scriptOut(t, `<!DOCTYPE html><style>body{margin:0;height:9000px}#box{height:100px;overflow:auto}#box div{height:3000px;padding-top:900px;box-sizing:border-box}#k{position:absolute;top:4000px}html.s{scroll-behavior:smooth}</style>
<div id=box><div><p id=in>in</p></div></div><p id=k>k<a id=a href="#k">a</a></p><script>
onload = () => setTimeout(async () => {
	const L = [], turn = (ms) => new Promise((r) => setTimeout(r, ms));
	const go = async (name, of, f) => {
		let n = 0, ends = 0;
		const w = of === window ? document : of, s = () => { n++; }, e = () => ends++;
		w.addEventListener("scroll", s); w.addEventListener("scrollend", e);
		f(); const at = () => of === window ? scrollY : of.scrollTop, first = at();
		await turn(1900);
		w.removeEventListener("scroll", s); w.removeEventListener("scrollend", e);
		L.push(name + ": " + first + " then " + at() + ", " + (n > 3 ? "glides" : n + " scroll") + ", " + ends + " scrollend");
	};
	await go("smooth", window, () => scrollTo({ top: 3600, behavior: "smooth" }));
	await go("same place", window, () => scrollTo({ top: 3600, behavior: "smooth" }));
	await go("another on the way", window, () => { scrollTo({ top: 0, behavior: "smooth" }); setTimeout(() => scrollTo({ top: 5000, behavior: "smooth" }), 300); });
	await go("box", box, () => box.scrollBy({ top: 400, behavior: "smooth" }));
	await go("into view", box, () => document.getElementById("in").scrollIntoView({ behavior: "smooth" }));
	document.documentElement.className = "s";
	await go("style", window, () => scrollTo(0, 2000));
	await go("style, instant", window, () => scrollTo({ top: 50, behavior: "instant" }));
	await go("link", window, () => a.click());
	await go("scrollTop", window, () => { document.documentElement.scrollTop = 10; });
	box.style.scrollBehavior = "smooth";
	await go("scrollTop of a box", box, () => { box.scrollTop = 5; });
	const says = async (p) => L.push(await p.then(JSON.stringify, String));
	await says(scrollTo({ top: 60, behavior: "smooth" }));
	const p = scrollTo({ top: 5000, behavior: "smooth" });
	setTimeout(() => scrollTo({ top: 7, behavior: "instant" }), 200);
	await says(p);
	await says(box.scrollTo(0, 5));
	await says(scrollTo({ behavior: "x" }));
	window.out = L.join("\n");
}, 300);
</script>
`)
	const want = `smooth: 0 then 3600, glides, 1 scrollend
same place: 3600 then 3600, 0 scroll, 0 scrollend
another on the way: 3600 then 5000, glides, 1 scrollend
box: 0 then 400, glides, 1 scrollend
into view: 400 then 916, glides, 1 scrollend
style: 0 then 2000, glides, 1 scrollend
style, instant: 50 then 50, 1 scroll, 1 scrollend
link: 50 then 4016, glides, 1 scrollend
scrollTop: 4016 then 10, glides, 1 scrollend
scrollTop of a box: 916 then 5, glides, 1 scrollend
{"interrupted":false}
{"interrupted":true}
{"interrupted":false}
TypeError: Failed to execute 'scrollTo' on 'Window': Failed to read the 'behavior' property from 'ScrollOptions': The provided value 'x' is not a valid enum value of type ScrollBehavior.`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// scriptOut is what the script of a page leaves in window.out.
func scriptOut(t *testing.T, html string) (out string) {
	t.Helper()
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
	for end := time.Now().Add(60 * time.Second); out == "" && time.Now().Before(end); s.Tick(t.Context(), 5*time.Millisecond) {
		if out, err = s.page.EvalV8(t.Context(), `window.out || ""`); err != nil {
			t.Fatal(err)
		}
	}
	return out
}
