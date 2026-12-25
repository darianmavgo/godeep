package content

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"
	"time"
)

// What the properties of shapes are on the way, and what the picture shows of
// them: the pixel at 5, 5 of an svg, drawn again into the layout that it is in.
func TestShapesMove(t *testing.T) {
	const ms = time.Millisecond
	for _, c := range []struct {
		name, svg, css, then string
		prop, want           string
		pixel                string
		kept                 bool // the layout
	}{
		{"fill", `<path id=s d="M0 0h20v20h-20z"/>`, "#s { fill: #000; transition: fill .1s linear }", "s.style.fill = '#c80'", "fill", "rgb(102, 68, 0)", "102 68 0 255", true},
		{"currentcolor", `<path id=s fill=currentColor d="M0 0h20v20h-20z"/>`, "svg { color: #000; transition: color .1s linear }", "s.parentNode.style.color = '#c80'", "", "", "102 68 0 255", true},
		{"from around", `<path id=s d="M0 0h20v20h-20z"/>`, "div { fill: #000; transition: fill .1s linear }", "s.parentNode.parentNode.style.fill = '#c80'", "", "", "102 68 0 255", true},
		{"to none", `<path id=s d="M0 0h20v20h-20z"/>`, "#s { fill: red; transition: fill .1s linear }", "s.style.fill = 'none'", "fill", "none", "0 0 0 0", true},
		{"opacity", `<g id=s><path d="M0 0h20v20h-20z"/></g>`, "#s { transition: opacity .1s linear }", "s.style.opacity = 0", "opacity", "0.5", "0 0 0 128", true},
		{"transform", `<g id=s><path d="M0 0h4v20h-4z"/></g>`, "#s { transition: transform .1s linear }", "s.style.transform = 'translateX(8px)'", "", "", "0 0 0 255", true},
		{"keyframes", `<path id=s d="M0 0h4v20h-4z"/>`, "@keyframes k { to { transform: translateX(8px) } }", "s.style.animation = 'k .1s linear'", "", "", "0 0 0 255", true},
		{"stroke width", `<path id=s stroke=red fill=none d="M0 0v20"/>`, "#s { stroke-width: 2; transition: stroke-width .1s linear }", "s.style.strokeWidth = '22px'", "stroke-width", "12px", "255 0 0 255", true},
		{"dashes", `<path id=s stroke=red stroke-width=20 fill=none d="M0 0v20"/>`, "#s { stroke-dasharray: 0 20; transition: stroke-dasharray .1s linear }", "s.style.strokeDasharray = '20 20'", "stroke-dasharray", "10px, 20px", "255 0 0 255", true},
		{"by a script", `<path id=s d="M0 0h20v20h-20z"/>`, "", "const a = s.animate({ fill: ['#000', '#c80'] }, 100); a.pause(); a.currentTime = 50", "", "", "102 68 0 255", true},
		{"used elsewhere", `<defs><g id=d><path id=s d="M0 0h20v20h-20z"/></g></defs><use href="#d"/>`, "", "s.setAttribute('d', 'M9 9h1v1z')", "", "", "0 0 0 0", false},
	} {
		p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<!doctype html><style>`+c.css+`</style><div>text <svg width=20 height=20>`+c.svg+`</svg></div><script>setTimeout(() => 0, 9999)</script>`, Options{Settle: ms})
		if err != nil {
			t.Fatal(err)
		}
		p.ShowMotion()
		first := p.LayoutBox(800, nil)
		if err := p.Eval(c.then, "then"); err != nil {
			t.Fatal(err)
		}
		p.LayoutBox(800, nil)
		if err := p.Runtime.Settle(t.Context(), 50*ms, time.Second); err != nil {
			t.Fatal(err)
		}
		p.Tick()
		if got := p.LayoutBox(800, nil); (got == first) != c.kept {
			t.Errorf("%s: the layout was kept: %v, want %v", c.name, got == first, c.kept)
		}
		if got := p.ComputedStyle(p.Doc.ByID("s"), c.prop); c.prop != "" && got != c.want {
			t.Errorf("%s: %s is %s, want %s", c.name, c.prop, got, c.want)
		}
		img := image.NewNRGBA(image.Rect(0, 0, 800, 100))
		p.RenderViewport(img, 1, nil)
		svg := p.Doc.First("svg")
		if px := p.Replaced[svg].(interface{ NRGBAAt(x, y int) color.NRGBA }).NRGBAAt(5, 5); strings.Trim(fmt.Sprint(px), "{}") != c.pixel {
			t.Errorf("%s: the picture has %v, want %s", c.name, px, c.pixel)
		}
		x, y, _, _, _ := p.Rect(svg)
		if px := img.NRGBAAt(int(x)+5, int(y)+5); c.name == "fill" && (px.R < 100 || px.R > 104 || px.G < 66 || px.G > 70) {
			t.Errorf("the page shows %v", px)
		}
		p.Close()
	}
}
