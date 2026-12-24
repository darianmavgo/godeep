package gomiumgio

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

// The text at the top of the window stays there when the window changes width.
func TestAnchorKeepsPlaceOnResize(t *testing.T) {
	waitLikeTheWindow(t)
	var rows strings.Builder
	for i := 1; i <= 60; i++ {
		id := ""
		if i == 30 {
			id = ` id="mid"`
		}
		rows.WriteString("<p" + id + ">" + strings.Repeat("word and more words here ", 40) + "</p>")
	}
	page := writeHTML(t, "a.html", `<!doctype html><body style="font:16px Arial">`+rows.String())
	w := open(t, "file:///"+strings.TrimPrefix(strings.ReplaceAll(page, `\`, "/"), "/")+"#mid")
	r := newRig(image.Pt(1100, 750))
	last := 0.0
	for i, size := range []image.Point{{1100, 750}, {800, 750}, {1728, 1000}, {1100, 750}} {
		r.size = size
		settle(t, w.win)
		for range 12 { // longer than resizeSettle
			r.frame(16*time.Millisecond, w.webView)
			w.takeBack(-1)
		}
		p := w.WebPage()
		_, y, _, _, ok := p.Rect(p.Doc.ByID("mid"))
		if !ok || math.Abs(y) > 1 {
			t.Errorf("%v: the paragraph is at %v (%v), want 0", size, y, ok)
		}
		if i > 0 && w.web.scrollY == last {
			t.Errorf("%v: still scrolled to %v, so nothing moved above it", size, last)
		}
		last = w.web.scrollY
	}
}

// It stays there too when only a part of the page is laid out again.
func TestScrollAnchorInPart(t *testing.T) {
	waitLikeTheWindow(t)
	rows := strings.Repeat(`<p style="margin:0;height:200px">row</p>`, 20)
	page := writeHTML(t, "a.html", `<!doctype html><style>html, body, main { height: 100%; margin: 0 } .big { height: 310px }</style><body><main><div id="top"></div>`+rows+`</main>`)
	w := open(t, "file:///"+strings.TrimPrefix(strings.ReplaceAll(page, `\`, "/"), "/"))
	r := newRig(image.Pt(800, 600))
	for _, c := range []struct {
		what, js string
		want     float64
	}{
		{"scrolled", `scrollTo(0, 1450)`, 1450},
		{"a banner grows", `document.getElementById("top").className = "big"`, 1760},
		{"it goes", `document.getElementById("top").className = ""`, 1450},
	} {
		if err := w.WebPage().Eval(c.js, "test"); err != nil {
			t.Fatal(err)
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
