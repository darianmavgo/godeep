package wasm

import (
	"context"
	"image"
	"image/color"
	"os"
	"testing"
)

func TestDrawExample(t *testing.T) {
	b, err := os.ReadFile("testdata/draw.wasm")
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 280, 120))
	if err := Run(context.Background(), b, img); err != nil {
		t.Fatal(err)
	}
	// clear color, title bar, red swatch, gold swatch at the right.
	want := []struct {
		x, y int
		c    color.NRGBA
	}{
		{2, 2, color.NRGBA{11, 18, 32, 255}},
		{20, 16, color.NRGBA{125, 211, 252, 255}},
		{20, 50, color.NRGBA{229, 57, 53, 255}},
		{70, 50, color.NRGBA{67, 160, 71, 255}},
		{120, 50, color.NRGBA{30, 136, 229, 255}},
		{280 - 52 + 4, 50, color.NRGBA{255, 196, 0, 255}},
	}
	for _, w := range want {
		got := img.NRGBAAt(w.x, w.y)
		if got != w.c {
			t.Fatalf("pixel %d,%d = %+v want %+v", w.x, w.y, got, w.c)
		}
	}
}
