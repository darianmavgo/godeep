package paint

import (
	"image/color"
	"testing"
)

func TestLineBelowTextLeavesLettersFree(t *testing.T) {
	img := painted(t, `<u style="font:40px/60px Go;text-decoration-color:red">apa</u>`)
	red := color.NRGBA{R: 255, A: 255}
	cols := 0
	first, last := -1, -1
	for x := range img.Rect.Dx() {
		for y := range min(60, img.Rect.Dy()) {
			if img.NRGBAAt(x, y) == red {
				if first < 0 {
					first = x
				}
				last = x
				cols++
				break
			}
		}
	}
	if cols == 0 {
		t.Fatal("no line")
	}
	if gap := last - first + 1 - cols; gap < 3 {
		t.Errorf("the line goes through the p: %d columns are free", gap)
	}
}

func TestClipPathAndOpacityInText(t *testing.T) {
	img := painted(t, `<div style="left:0;top:0;background:#00f;clip-path:polygon(0 0,100% 0,0 100%)"></div><i style="opacity:0">gone</i>`)
	if c := img.NRGBAAt(5, 5); c != (color.NRGBA{B: 255, A: 255}) {
		t.Errorf("inside: %v", c)
	}
	if c := img.NRGBAAt(35, 35); c != (color.NRGBA{R: 255, G: 255, B: 255, A: 255}) {
		t.Errorf("outside: %v", c)
	}
	for y := 41; y < img.Rect.Dy(); y++ {
		for x := range img.Rect.Dx() {
			if c := img.NRGBAAt(x, y); c != (color.NRGBA{R: 255, G: 255, B: 255, A: 255}) {
				t.Fatalf("%v at %d,%d", c, x, y)
			}
		}
	}
}
