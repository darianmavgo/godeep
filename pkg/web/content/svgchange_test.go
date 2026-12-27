package content

import (
	"image"
	"testing"
)

// A drawing is made again when a shape in it changes, comes or goes, though no style does.
func TestSVGShapeChanges(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<!doctype html><style>body{margin:0;background:#000}svg{position:absolute;width:100px;height:80px}path{stroke:#fff;stroke-width:4px}</style>
<svg><path></path></svg>`, Options{ViewportWidth: 200, ViewportHeight: 100})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	for _, c := range []struct {
		do     string
		is, no image.Point
	}{
		{``, image.Point{}, image.Pt(50, 20)},
		{`document.querySelector("path").setAttribute("d", "M0 20H100")`, image.Pt(50, 20), image.Pt(50, 60)},
		{`document.querySelector("path").setAttribute("d", "M0 60H100")`, image.Pt(50, 60), image.Pt(50, 20)},
		{`document.querySelector("path").removeAttribute("d")`, image.Point{}, image.Pt(50, 60)},
		{`document.querySelector("path").setAttribute("d", "M0 20H100")`, image.Pt(50, 20), image.Pt(50, 60)},
		{`document.querySelector("path").remove()`, image.Point{}, image.Pt(50, 20)},
	} {
		if _, err := p.EvalConsole(c.do); err != nil {
			t.Fatal(err)
		}
		m := image.NewNRGBA(image.Rect(0, 0, 200, 100))
		p.RenderViewport(m, 1, nil)
		if c.is != (image.Point{}) && m.NRGBAAt(c.is.X, c.is.Y).R != 255 {
			t.Errorf("after %s: nothing at %v", c.do, c.is)
		}
		if m.NRGBAAt(c.no.X, c.no.Y).R != 0 {
			t.Errorf("after %s: still something at %v", c.do, c.no)
		}
	}
}

// offsetWidth and offsetHeight are as before transforms.
func TestOffsetSizeTransformed(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<!doctype html><div style="transform:scale(.5)"><i id=a style="display:inline-block;width:12px;height:14px;transform:scale(.8)"></i></div>`, Options{ViewportWidth: 200, ViewportHeight: 100})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	if got, err := p.EvalConsole(`a.offsetWidth + "x" + a.offsetHeight`); err != nil || got != `"12x14"` {
		t.Errorf("got %v, %v, want 12x14", got, err)
	}
}

// A drawing with overflow: visible shows what is outside of its box, others don't.
func TestSVGOverflow(t *testing.T) {
	for _, style := range []string{"position:absolute;left:50px;top:50px", "display:block;margin:50px", "margin:50px", "margin:50px;transform:translate(0)"} {
		p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<!doctype html><style>body{margin:0;background:#000;line-height:0}circle{fill:#fff}</style>
<svg width=60 height=40 style="`+style+`"><circle cx=0 cy=0 r=20></circle></svg>`, Options{ViewportWidth: 200, ViewportHeight: 150})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { p.Close() })
		for _, c := range []struct {
			do   string
			want uint8
		}{{``, 0}, {`document.querySelector("svg").style.overflow = "visible"`, 255}, {`document.querySelector("svg").style.overflow = ""`, 0}} {
			if _, err := p.EvalConsole(c.do); err != nil {
				t.Fatal(err)
			}
			for _, scale := range []float64{1, 1.5} {
				m := image.NewNRGBA(image.Rect(0, 0, int(200*scale), int(150*scale)))
				p.RenderViewport(m, scale, nil)
				at := func(x, y float64) uint8 { return m.NRGBAAt(int(x*scale), int(y*scale)).R }
				if at(55, 55) != 255 || at(40, 45) != c.want || at(55, 35) != c.want || at(20, 20) != 0 {
					t.Errorf("%s, %s at %g: inside %d, outside %d and %d, not %d", style, c.do, scale, at(55, 55), at(40, 45), at(55, 35), c.want)
				}
			}
		}
	}
}
