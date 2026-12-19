package skia

import (
	"image"
	"testing"
)

func TestDecodeSVG(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48" viewBox="0 0 48 48">
		<rect x="0" y="0" width="48" height="48" fill="#ffffff"/>
		<circle cx="24" cy="24" r="16" fill="#4285f4"/>
		<path d="M20 20 L28 20 L28 28 L20 28 Z" fill="#ea4335"/>
	</svg>`
	img, format, err := Decode([]byte(svg))
	if err != nil {
		t.Fatalf("Decode SVG: %v", err)
	}
	if format != "svg" {
		t.Fatalf("format = %q, want svg", format)
	}
	nrgba := img.(*image.NRGBA)
	if nrgba.Bounds().Dx() != 48 || nrgba.Bounds().Dy() != 48 {
		t.Fatalf("bounds = %v", nrgba.Bounds())
	}
	center := nrgba.NRGBAAt(24, 24)
	if center.R != 0xea || center.G != 0x43 || center.B != 0x35 {
		t.Fatalf("center path pixel = %+v, want #ea4335", center)
	}
	ring := nrgba.NRGBAAt(12, 24)
	if ring.R != 0x42 || ring.G != 0x85 || ring.B != 0xf4 {
		t.Fatalf("circle pixel = %+v, want #4285f4", ring)
	}
}
