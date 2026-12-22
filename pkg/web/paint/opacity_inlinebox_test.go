package paint

import (
	"image/color"
	"strings"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
)

func TestPaintOpacityPropagationAndInlineBox(t *testing.T) {
	doc, err := dom.Parse(strings.NewReader(`<!doctype html><html><body style="margin:0; background:#ffffff">
		<div style="opacity:0.5">
			<span style="display:inline-block; width:40px; height:20px; background:#000000"></span>
		</div>
	</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	ua, _ := css.ParseUserAgent()
	styles := css.Apply(doc, ua)
	root := layout.Layout(doc, styles, nil, nil, 200)
	img := Paint(root, 200)

	// Center of the 40x20 black inline-block inside an opacity:0.5 parent over white
	// should blend to mid-gray (~128), NOT solid black (0) or pure white (255).
	px := img.NRGBAAt(20, 10)
	if px == (color.NRGBA{R: 255, G: 255, B: 255, A: 255}) {
		t.Fatalf("inline-block was not painted at (20,10): got %+v", px)
	}
	if px.R < 100 || px.R > 160 {
		t.Fatalf("expected ~50%% opacity gray (~128), got %+v", px)
	}
}
