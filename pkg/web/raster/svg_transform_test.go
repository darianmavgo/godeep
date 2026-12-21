package skia

import (
	"image"
	"image/color"
	"testing"
)

func TestSVGGroupTransformOnShapes(t *testing.T) {
	svg := `<svg width="40" height="40" viewBox="0 0 40 40">
		<g transform="translate(20, 10) scale(2)">
			<rect x="0" y="0" width="5" height="5" fill="#ff0000"/>
		</g>
	</svg>`
	img, _, err := DecodeSVG([]byte(svg))
	if err != nil {
		t.Fatalf("DecodeSVG: %v", err)
	}
	nrgba := img.(*image.NRGBA)
	// Translated to (20, 10) with size 10x10 -> (25, 15) must be red, (2, 2) must be transparent.
	if got := nrgba.NRGBAAt(25, 15); got != (color.NRGBA{R: 255, A: 255}) {
		t.Fatalf("transformed rect at (25,15) = %+v, want red", got)
	}
	if got := nrgba.NRGBAAt(2, 2); got.A != 0 {
		t.Fatalf("untransformed origin (2,2) = %+v, want transparent", got)
	}
}

func TestSVGViewBoxAspectRatioAndTargetSize(t *testing.T) {
	// Only width specified with 2:1 viewBox -> height must preserve aspect ratio (24).
	svg := `<svg width="48" viewBox="0 0 24 12"><rect x="0" y="0" width="24" height="12" fill="#00ff00"/></svg>`
	img, _, err := DecodeSVG([]byte(svg))
	if err != nil {
		t.Fatalf("DecodeSVG: %v", err)
	}
	if img.Bounds().Dx() != 48 || img.Bounds().Dy() != 24 {
		t.Fatalf("bounds = %v, want 48x24", img.Bounds())
	}

	// Explicit CSS target size 64x32 on a 16x16 viewBox uses xMidYMid meet (centered 32x32 square).
	square := `<svg viewBox="0 0 16 16"><rect x="0" y="0" width="16" height="16" fill="#0000ff"/></svg>`
	img2, _, err := DecodeSVGWithOptions([]byte(square), color.NRGBA{A: 255}, 64, 32)
	if err != nil {
		t.Fatalf("DecodeSVGWithOptions: %v", err)
	}
	nrgba := img2.(*image.NRGBA)
	if nrgba.Bounds().Dx() != 64 || nrgba.Bounds().Dy() != 32 {
		t.Fatalf("target bounds = %v, want 64x32", nrgba.Bounds())
	}
	if got := nrgba.NRGBAAt(32, 16); got != (color.NRGBA{B: 255, A: 255}) {
		t.Fatalf("center (32,16) = %+v, want blue", got)
	}
	// Left letterbox margin (4, 16) should remain transparent under xMidYMid meet.
	if got := nrgba.NRGBAAt(4, 16); got.A != 0 {
		t.Fatalf("letterbox (4,16) = %+v, want transparent", got)
	}
}
