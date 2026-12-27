package content

import (
	"image"
	"image/color"
	"testing"
)

// What is in a part of a table that is a layer is drawn with it, not under it.
func TestTableLayers(t *testing.T) {
	cell := `<td style="padding:0;width:20px;height:20px"><div style="height:20px;background:#0f0"></div>`
	for _, st := range []string{"position:sticky;top:0;z-index:2", "position:relative;z-index:1", "position:relative"} {
		for _, page := range []string{
			`<table style="border-spacing:0"><thead style="background:#f00;` + st + `"><tr>` + cell + `</table>`,
			`<table style="border-spacing:0"><tr style="background:#f00;` + st + `">` + cell + `</table>`,
		} {
			p := loadHTML(t, `<!doctype html><body style="margin:0">`+page)
			img := image.NewNRGBA(image.Rect(0, 0, 40, 40))
			p.RenderViewport(img, 1, nil)
			if got := img.NRGBAAt(10, 10); got != (color.NRGBA{0, 255, 0, 255}) {
				t.Errorf("%s: %v", page, got)
			}
		}
	}
}
