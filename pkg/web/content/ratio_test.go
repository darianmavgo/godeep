package content

import (
	"context"
	"fmt"
	"net/url"
	"testing"
)

// TestPixelRatio moves a page to a sharper screen.
func TestPixelRatio(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", `<!doctype html><style>body{margin:0}@media(min-resolution:2x){#a{width:70px}}#a{border:1.75px solid}</style>
<div id=a>x</div><img id=i src=a1.png srcset="a2.png 2x"><script>
let n=0;const m=matchMedia("(min-resolution: 1.5dppx)");m.onchange=()=>n++;
const say=()=>[devicePixelRatio,m.matches,n,getComputedStyle(a).borderTopWidth,a.offsetWidth>70&&a.offsetWidth<80,i.currentSrc.slice(-6)].join(" ")</script>`, Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	say := func() string {
		v, err := p.EvalConsole("say()")
		return fmt.Sprint(v, err)
	}
	if got := say(); got != `"1 false 0 1px false a1.png"<nil>` {
		t.Error(got)
	}
	p.SetPixelRatio(2)
	p.Tick()
	if got := say(); got != `"2 true 1 1.5px true a2.png"<nil>` {
		t.Error(got)
	}
	p.SetPixelRatio(1)
	p.Tick()
	if got := say(); got != `"1 false 2 1px false a1.png"<nil>` {
		t.Error(got)
	}
}

// TestImageSetURLs makes the plain names in an image-set() of a stylesheet absolute.
func TestImageSetURLs(t *testing.T) {
	u, _ := url.Parse("https://example.test/css/a.css")
	got := rewriteStylesheetURLs(`a{background:image-set("x.png" 1x, url(y.png) 2x type("image/png"));content:"x.png"}`, u, "", nil)
	want := `a{background:image-set(url("https://example.test/css/x.png") 1x, url("https://example.test/css/y.png") 2x type("image/png"));content:"x.png"}`
	if got != want {
		t.Error(got)
	}
}
