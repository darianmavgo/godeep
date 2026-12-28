package content

import (
	"image"
	"image/color"
	"strconv"
	"strings"
	"testing"

	"github.com/darianmavgo/gomium/web/layout"
)

// A field without styles of the page has the browser's thin line around it at
// any scale of the screen, and one with a background or border its CSS border.
func TestOwnBorderAtScales(t *testing.T) {
	fields := []struct {
		html string
		own  bool
	}{
		{`<input>`, true}, {`<button>b</button>`, true}, {`<input type=submit>`, true}, {`<input style="color:red">`, true}, {`<input type=number>`, true},
		{`<select><option>a</select>`, true}, {`<textarea></textarea>`, true}, {`<input type=color>`, true}, {`<button style="box-shadow:0 0 1px red">b</button>`, true},
		{`<input style="background:#fff">`, false}, {`<button style="background:#efefef">b</button>`, false}, {`<input style="border-color:#767676">`, false},
		{`<input style="border-radius:4px">`, false}, {`<input style="box-shadow:0 0 1px red">`, false},
	}
	var doc strings.Builder
	doc.WriteString("<!doctype html>")
	for i, f := range fields {
		tag := 1 + strings.IndexAny(f.html[1:], " >")
		doc.WriteString("<p>" + f.html[:tag] + " id=f" + strconv.Itoa(i) + f.html[tag:])
	}
	for _, s := range []float64{1, 1.25, 1.5, 1.75, 2} {
		p := loadHTML(t, doc.String())
		dst := image.NewNRGBA(image.Rect(0, 0, int(800*s), int(900*s)))
		p.RenderViewport(dst, s, nil)
		for i, f := range fields {
			x, y, w, h, _ := layout.NodeRect(p.LayoutBox(800, nil), p.Doc.ByID("f"+strconv.Itoa(i)))
			at := func(yy, in float64) color.NRGBA { return dst.NRGBAAt(int((x+w/2)*s), int(yy*s+0.5)+int(in)) }
			line := color.NRGBA{118, 118, 118, 255}
			// The line is thin: past it comes the background.
			own := at(y, 0) == line && at(y+h, -1) == line && at(y, max(1, float64(int(s)))) != line
			if own != f.own {
				t.Errorf("%s at %g: own %v; %v %v %v", f.html, s, own, at(y, 0), at(y, 1), at(y+h, -1))
			}
		}
	}
}
