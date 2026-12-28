package content

import (
	"context"
	"testing"
)

// What snaps in one page is nothing that another has to lay out for: the inspected page
// has a scroll-snap-type, and the page of the developer tools asks for the position of
// everything that it hides.
func TestSnapsAreOfOnePage(t *testing.T) {
	open := func(html string) *Page {
		p, err := LoadHTML(context.Background(), "http://a.test/", html, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { p.Close() })
		p.LayoutBox(800, nil)
		return p
	}
	open(`<style>#a { height: 50px; overflow: auto; scroll-snap-type: y mandatory } #a div { height: 80px; scroll-snap-align: start }</style><div id=a><div></div><div></div></div>`)
	p := open(`<div id=a style="height: 50px; overflow: auto"><div style="height: 200px"></div></div><p id=b>x</p>`)
	n := p.Doc.ByID("a")
	p.stylesDirty = true
	if x, y := p.ScrollOffset(n); x != 0 || y != 0 || !p.stylesDirty {
		t.Error("the position of what was never scrolled took a layout")
	}
	if got, _ := p.EvalConsole(`a.scrollTop = 0; a.scrollLeft = 0; a.scrollTo(0, 0); a.scrollTop`); got != "0" {
		t.Error("scrollTop: ", got)
	}
	if got, _ := p.EvalConsole(`a.scrollTop = 20; a.scrollTop = 0; a.scrollTop`); got != "0" {
		t.Error("scrollTop after it was scrolled back: ", got)
	}
	for _, c := range []struct{ what, js string }{
		{"a sheet", `document.head.append(Object.assign(document.createElement("style"), { textContent: "#a { scroll-snap-type: y mandatory }" }))`},
		{"a style attribute", `a.style.scrollSnapType = "y mandatory"`},
	} {
		p := open(`<div id=a style="height: 50px; overflow: auto"><div style="height: 30px"></div><div style="height: 200px; scroll-snap-align: start"></div></div>`)
		p.EvalConsole(c.js)
		if got, _ := p.EvalConsole(`a.scrollTop`); got != "30" {
			t.Errorf("scrollTop with %s: %s, want 30", c.what, got)
		}
	}
}
