package skia

import (
	"image"
	"testing"
)

func TestDecodeSVGShieldsBadgeText(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="20">
		<clipPath id="r"><rect width="100" height="20" rx="3" fill="#fff"/></clipPath>
		<g clip-path="url(#r)">
			<rect width="50" height="20" fill="#555"/>
			<rect x="50" width="50" height="20" fill="#007ec6"/>
		</g>
		<g fill="#fff" text-anchor="middle" font-family="Verdana,Geneva,sans-serif" font-size="110">
			<text x="250" y="140" transform="scale(.1)">Go</text>
			<text x="750" y="140" transform="scale(.1)">1.25</text>
		</g>
	</svg>`
	img, kind, err := DecodeSVG([]byte(svg))
	if err != nil {
		t.Fatalf("DecodeSVG: %v", err)
	}
	if kind != "svg" {
		t.Fatalf("expected kind=svg, got %q", kind)
	}
	nrgba, ok := img.(*image.NRGBA)
	if !ok {
		t.Fatalf("expected *image.NRGBA")
	}
	// Verify white text pixels were actually drawn on top of the dark gray (#555) left half.
	whitePixels := 0
	for y := 2; y < 18; y++ {
		for x := 5; x < 45; x++ {
			c := nrgba.NRGBAAt(x, y)
			if c.R > 180 && c.G > 180 && c.B > 180 {
				whitePixels++
			}
		}
	}
	if whitePixels < 10 {
		t.Fatalf("expected white SVG text pixels on left half of badge, got only %d", whitePixels)
	}
}
