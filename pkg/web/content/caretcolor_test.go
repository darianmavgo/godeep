package content

import (
	"image"
	"testing"

	"github.com/darianmavgo/gomium/web/dom"
)

// The colors are those that Chrome computes, and the caret is drawn in its own.
func TestCaretColor(t *testing.T) {
	p := loadHTML(t, `<!DOCTYPE html><div id=a style="caret-color:red"><input id=b><p id=c style="caret-color:auto;color:#00f"></p></div><input id=d style="caret-color:transparent"><input id=e style="caret-color:currentcolor;color:rgb(1,2,3)"><textarea id=f style="caret-color:rgba(0,128,0,.5)"></textarea><div id=g style="color:rgb(9,8,7);caret-color:currentcolor"><p id=h style="color:rgb(1,1,1)"></p></div>`)
	defer p.Close()
	evals(t, p, [][2]string{
		{"[...'abcdefgh'].map(i=>getComputedStyle(document.getElementById(i)).caretColor).join(' | ')", "rgb(255, 0, 0) | rgb(255, 0, 0) | rgb(0, 0, 255) | rgba(0, 0, 0, 0) | rgb(1, 2, 3) | rgba(0, 128, 0, 0.5) | rgb(9, 8, 7) | rgb(1, 1, 1)"},
	})
	var in *dom.Node
	for n := range p.Styles {
		if n.Get("id") == "b" {
			in = n
		}
	}
	p.SetViewport(400, 300)
	dst := image.NewNRGBA(image.Rect(0, 0, 400, 300))
	p.RenderViewport(dst, 1, in)
	red := 0
	for y := range 60 {
		for x := range 100 {
			if c := dst.NRGBAAt(x, y); c.R > 200 && c.G < 160 && c.B < 160 {
				red++
			}
		}
	}
	if red < 8 {
		t.Errorf("%d red pixels, want a caret of them", red)
	}
}
