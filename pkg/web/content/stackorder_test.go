package content

import (
	"image"
	"image/color"
	"strings"
	"testing"
)

// An item that is out of the flow is painted at its place in the document:
// over the positioned items before it, and under those after it.
func TestPositionedItemsKeepTheirOrder(t *testing.T) {
	cover := `<div style="position:absolute;inset:0;background:#f00;STY"></div>`
	item := `<div style="position:relative;background:#0f0;height:50px;width:50px">x</div>`
	red, green := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 255, 0, 255}
	for _, box := range []string{"block", "flex", "flex;flex-direction:column", "flex;flex-direction:row-reverse;justify-content:flex-end", "flex;flex-direction:column-reverse;justify-content:flex-end", "grid"} {
		for _, c := range []struct {
			in, sty string
			want    color.NRGBA
		}{
			{cover + item, "", green},
			{item + cover, "", red},
			{`<p style="display:contents">` + cover + item + `</p>`, "", green},
			{"text" + cover + item, "", green},
			{cover + item, "z-index:1", red},
			{item + cover, "z-index:-1", green},
			{cover + item, "order:1", red},
		} {
			if box == "block" && strings.HasPrefix(c.sty, "order") {
				continue
			}
			if strings.HasPrefix(c.in, "text") && box != "block" && !strings.Contains(box, "column-reverse") && box != "flex;flex-direction:column" {
				continue // the text is beside the item there
			}
			p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<!doctype html><body style="margin:0"><div style="position:relative;height:90px;display:`+box+`">`+strings.Replace(c.in, "STY", c.sty, 1)+`</div>`, Options{ViewportWidth: 400, ViewportHeight: 300})
			if err != nil {
				t.Fatal(err)
			}
			img := image.NewNRGBA(image.Rect(0, 0, 400, 300))
			p.RenderViewport(img, 1, nil)
			if got := img.NRGBAAt(40, 45); got != c.want {
				t.Errorf("%s: %s with %q: %v, want %v", box, c.in, c.sty, got, c.want)
			}
			p.Close()
		}
	}
}
