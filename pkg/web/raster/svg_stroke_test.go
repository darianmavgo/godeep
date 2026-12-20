package skia

import (
	"image/color"
	"testing"
)

func TestSVGStrokeCurrentColorAndPrimitives(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
  <circle cx="12" cy="12" r="9"/>
  <line x1="6" y1="12" x2="18" y2="12"/>
  <polyline points="12,6 18,12 12,18"/>
</svg>`)
	accent := color.NRGBA{R: 56, G: 189, B: 248, A: 255}
	img, kind, err := DecodeSVGWithColor(svg, accent)
	if err != nil {
		t.Fatalf("DecodeSVGWithColor: %v", err)
	}
	if kind != "svg" {
		t.Fatalf("kind = %q, want svg", kind)
	}
	// Center of the horizontal line (12, 12) must be stroked in accent color.
	c := color.NRGBAModel.Convert(img.At(12, 12)).(color.NRGBA)
	if c.A == 0 || c.R != accent.R || c.G != accent.G || c.B != accent.B {
		t.Fatalf("center stroke pixel = %+v, want accent %+v", c, accent)
	}
	// Corner (0, 0) outside the circle must remain transparent (fill="none").
	corner := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA)
	if corner.A != 0 {
		t.Fatalf("corner pixel = %+v, want transparent", corner)
	}
}

func TestFontFallbackListResolution(t *testing.T) {
	loadBuiltins()
	monoFam := resolveFontFamily(`"JetBrains Mono", "Fira Code", monospace`)
	wantMono := genericFamilies["monospace"]
	if monoFam != wantMono {
		t.Fatalf("mono fallback = %q, want %q", monoFam, wantMono)
	}
	sansFam := resolveFontFamily(`"DoesNotExist", system-ui, sans-serif`)
	wantSans := genericFamilies["system-ui"]
	if sansFam != wantSans {
		t.Fatalf("sans fallback = %q, want %q", sansFam, wantSans)
	}
}
