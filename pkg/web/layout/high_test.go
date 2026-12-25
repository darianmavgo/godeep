package layout

import (
	"math"
	"testing"

	"godeep/pkg/web/raster"
)

// A box is as wide as the picture in it that is a part of its height, where
// that is known. The widths are those of Chromium 162.
func TestWidthOfPicturePartOfHeight(t *testing.T) {
	const pic = `<svg style="height:100%" viewBox="0 0 20 10"></svg>`
	for _, c := range []struct {
		name, html string
		w          float64
	}{
		{"row", `<a style="display:inline-flex"><span id=x style="display:inline-flex;height:54px"><svg style="height:100%;max-height:100%;max-width:100%;padding-right:16px;box-sizing:border-box" viewBox="0 0 189 53"></svg></span></a>`, 208.566},
		{"float", `<div id=x style="float:left;height:100px"><div style="height:50%">` + pic + `</div></div>`, 100},
		{"limited", `<div id=x style="float:left;height:100px;max-height:60px">` + pic + `</div>`, 120},
		{"border-box", `<div id=x style="float:left;height:100px;padding:10px;border:1px solid;box-sizing:border-box">` + pic + `</div>`, 178},
		{"calc", `<div id=x style="float:left;height:100px"><svg style="height:calc(100% - 20px)" viewBox="0 0 20 10"></svg></div>`, 160},
		{"placed", `<div style="position:relative;height:80px"><div id=x style="position:absolute;height:50%">` + pic + `</div></div>`, 80},
		{"in an inline box", `<div id=x style="float:left;height:40px"><b>` + pic + `</b></div>`, 80},
		{"stretched", `<div style="display:flex;height:60px"><div id=x>` + pic + `</div></div>`, 120},
		{"not known", `<span id=x style="display:inline-block;min-height:40px"><svg style="height:100%" viewBox="0 0 20 10" width=30></svg></span>`, 30},
	} {
		doc, styles := styled(t, `<!doctype html><body style="margin:0">`+c.html+`</body>`)
		b := Layout(doc, styles, nil, skia.NewFonts(), 800).ByID("x")
		if b == nil || math.Abs(b.W-c.w) > 0.1 {
			t.Errorf("%s: %+v wide, want %v", c.name, b.W, c.w)
		}
	}
}
