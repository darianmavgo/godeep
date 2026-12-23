package skia

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// Google's logo is a picture in the svg, cut to a shape.
func TestSVGImageAndClipPath(t *testing.T) {
	red := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := range 16 {
		red.SetNRGBA(i%4, i/4, color.NRGBA{255, 0, 0, 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, red); err != nil {
		t.Fatal(err)
	}
	data := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	svg := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="40" height="40" viewBox="0 0 20 20">
		<defs><clipPath id="a"><path d="M0 0H10V20H0z" fill="none"/></clipPath></defs>
		<g clip-path="url(#a)"><image width="20" height="20" xlink:href="` + data + `"/></g>
		<rect x="15" y="0" width="5" height="20" fill="#00f"/></svg>`
	img, _, err := DecodeSVG([]byte(svg))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		x, y int
		want color.NRGBA
	}{
		{10, 20, color.NRGBA{255, 0, 0, 255}}, // the picture
		{25, 20, color.NRGBA{}},               // cut away
		{35, 20, color.NRGBA{0, 0, 255, 255}}, // after the group
	} {
		if got := img.(*image.NRGBA).NRGBAAt(c.x, c.y); got != c.want {
			t.Errorf("(%d,%d) is %v, want %v", c.x, c.y, got, c.want)
		}
	}
}
