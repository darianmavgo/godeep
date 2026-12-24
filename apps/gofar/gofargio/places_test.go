package gofargio

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"
)

// A page that is loaded again, or gone back to, shows the part that it showed
// before, and a link to a part of a page shows that.
func TestPlaces(t *testing.T) {
	waitLikeTheWindow(t)
	rows := strings.Repeat(`<div style="height:200px">row</div>`, 10)
	html := func(script string) string {
		return `<!doctype html><style>#mid{scroll-margin-top:30px} #mid:target{height:50px}</style><body style="margin:0">` +
			rows + `<p id="mid" style="margin:0">mid</p>` + rows + `<script>` + script + `</script>`
	}
	page := writeHTML(t, "a.html", html(""))
	w := open(t, page)
	r := newRig(image.Pt(800, 600))
	run := func() {
		for range 4 {
			r.frame(16*time.Millisecond, w.webView)
			w.takeBack(-1)
		}
	}
	at := func(what string, want float64) {
		t.Helper()
		settle(t, w.win)
		run()
		if y := math.Round(w.web.scrollY); y != want {
			t.Errorf("%s: at %v, want %v (%q, %v)", what, y, want, w.history[w.at], w.err)
		}
	}
	at("new page", 0)
	w.scrollWebBy(700)
	w.reload()
	at("loaded again", 700)
	w.navigate(writeHTML(t, "b.html", html("")), true)
	at("another page", 0)
	w.scrollWebBy(300)
	w.goBack(-1)
	at("back", 700)
	w.goBack(1)
	at("forward", 300)
	if err := w.WebPage().Eval(`location.hash = "mid"`, "test"); err != nil {
		t.Fatal(err)
	}
	at("a script goes to a part", 1970)
	if _, _, _, h, _ := w.WebPage().Rect(w.WebPage().Doc.ByID("mid")); h != 50 {
		t.Errorf(":target: the part is %v high, want 50", h)
	}
	if err := w.WebPage().Eval(`history.scrollRestoration = "manual"`, "test"); err != nil {
		t.Fatal(err)
	}
	w.scrollWebBy(100)
	w.reload()
	at("the script restores the place", 1970)

	w = open(t, "file:///"+strings.TrimPrefix(strings.ReplaceAll(page, `\`, "/"), "/")+"#mid")
	at("link to a part", 1970)
}

// What is in the window stays there when the page above it changes its height.
func TestScrollAnchor(t *testing.T) {
	waitLikeTheWindow(t)
	rows := strings.Repeat(`<div class="row" style="height:200px">row</div>`, 10)
	page := writeHTML(t, "a.html", `<!doctype html><body style="margin:0"><div id="top"></div><main><section>`+rows+`</section><p id="mid" style="margin:0;height:900px">mid</p>`+rows+`</main>`)
	w := open(t, "file:///"+strings.TrimPrefix(strings.ReplaceAll(page, `\`, "/"), "/")+"#mid")
	r := newRig(image.Pt(800, 600))
	for _, c := range []struct {
		what, js string
		want     float64
	}{
		{"link to a part", ``, 2000},
		{"a banner comes", `document.getElementById("top").innerHTML = '<div style="height:310px">x</div>'`, 2310},
		{"rows go", `for (let i = 0; i < 3; i++) document.querySelector(".row").remove()`, 1710},
		{"below it", `document.querySelector("main").insertAdjacentHTML("beforeend", '<div style="height:500px">x</div>')`, 1710},
		{"the script scrolls as well", `document.getElementById("top").innerHTML = ""; scrollTo(0, 1450)`, 1450},
		{"the page moves what holds it", `document.querySelector("main").style.paddingTop = "100px"`, 1450},
		{"at the top", `scrollTo(0, 0)`, 0},
		{"a banner at the top", `document.getElementById("top").innerHTML = '<div style="height:310px">x</div>'`, 0},
	} {
		if c.js != "" {
			if err := w.WebPage().Eval(c.js, "test"); err != nil {
				t.Fatal(err)
			}
		}
		settle(t, w.win)
		for range 4 {
			r.frame(16*time.Millisecond, w.webView)
			w.takeBack(-1)
		}
		if y := math.Round(w.web.scrollY); y != c.want {
			t.Errorf("%s: at %v, want %v", c.what, y, c.want)
		}
	}
}
