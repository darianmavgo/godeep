package content

import (
	"image"
	"image/color"
	"testing"

	"github.com/darianmavgo/gomium/web/paint"
)

// A background that is fixed to the window is placed in that, also when the
// page has scrolled and only the rest of it is painted.
func TestBackgroundFixedToTheWindow(t *testing.T) {
	p := loadHTML(t, `<!doctype html><style>body{margin:0;height:900px}div{position:absolute;left:33px;top:47px;width:100px;height:200px;background:repeating-linear-gradient(90deg,#f00 0 1px,#fff 0 100%) fixed 0 0/10px 10px}p{position:absolute;margin:0;left:150px;top:0;width:50px;height:900px;background:linear-gradient(#00f 0 50%,#0f0 0) fixed}#m{background-attachment:fixed,local}</style><div></div><p></p><i id=m></i>`)
	img := image.NewNRGBA(image.Rect(0, 0, 200, 300))
	var in paint.Sliding
	img = in.New(image.Pt(200, 300))
	p.RenderViewport(img, 1, nil)
	red, white, blue, green := color.NRGBA{255, 0, 0, 255}, color.NRGBA{255, 255, 255, 255}, color.NRGBA{0, 0, 255, 255}, color.NRGBA{0, 255, 0, 255}
	check := func(when string, top int) {
		t.Helper()
		for _, c := range []struct {
			x, y int
			want color.NRGBA
		}{{40, 100, red}, {41, 100, white}, {43, 100, white}, {130, 100, red}, {160, 140, blue}, {160, 160, green}} {
			if got := img.NRGBAAt(c.x, top+c.y); got != c.want {
				t.Errorf("%s: at %d, %d it is %v, want %v", when, c.x, c.y, got, c.want)
			}
		}
	}
	check("at the top", 0)
	img.Rect = img.Rect.Add(image.Pt(0, 30))
	p.ScrollViewport(img, &in, 1, nil, 0)
	check("scrolled", 30)
	evals(t, p, [][2]string{
		{`getComputedStyle(document.querySelector("div")).backgroundAttachment`, "fixed"},
		{`getComputedStyle(document.body).backgroundAttachment`, "scroll"},
	})
}
