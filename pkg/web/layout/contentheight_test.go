package layout

import (
	"testing"

	skia "godeep/pkg/web/raster"
)

// Heights of boxes with limits that go by what is in them, as Chromium 162
// gives them.
func TestLimitsByContent(t *testing.T) {
	for _, c := range []struct {
		page string
		want float64
	}{
		{`<div id=x style="height:300px;max-height:min-content"><p></p></div>`, 20},
		{`<div id=x style="height:5px;min-height:max-content"><p></p></div>`, 20},
		{`<div style="height:100px"><div id=x style="height:300px;max-height:stretch"><p></p></div></div>`, 100},
		{`<div><div id=x style="height:300px;max-height:stretch"><p></p></div></div>`, 300},
		{`<div style="display:flex;height:100px"><div id=x style="max-height:min-content"><p></p></div></div>`, 20},
		{`<div style="display:flex;flex-direction:column;height:100px"><div id=x style="flex:1;max-height:min-content"><p></p></div></div>`, 20},
	} {
		doc, styles := styled(t, `<style>body{margin:0}p{margin:0;height:20px}</style>`+c.page)
		if got := Layout(doc, styles, nil, skia.NewFonts(), 400).ByID("x"); got == nil || got.H != c.want {
			t.Errorf("%s: %v, want %g high", c.page, got, c.want)
		}
	}
}
