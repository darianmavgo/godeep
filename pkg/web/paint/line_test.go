package paint

import (
	"image/color"
	"strconv"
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

// A drop-down that is narrower than its text cuts it off where its room ends, through a
// letter if need be, as Chromium does.
func TestNarrowMenu(t *testing.T) {
	const sel = `<select style="appearance:none;border:none;margin:0;background:#fff;color:#000;font:20px Go;display:block;height:30px;padding:0 20px 0 8px;width:`
	ink := func(style string) (first, last int) {
		img := painted(t, sel+style+`"><option>mmmmmm</select>`)
		first, last = -1, -1
		for x := range img.Rect.Dx() {
			for y := range min(30, img.Rect.Dy()) {
				if c := img.NRGBAAt(x, y); c.R < 200 {
					if last = x; first < 0 {
						first = x
					}
					break
				}
			}
		}
		return first, last
	}
	whole, _ := ink("300px")
	most := 0
	for _, w := range []int{60, 63, 66, 69, 72, 75} {
		first, last := ink(strconv.Itoa(w) + "px")
		if first != whole || last >= w-20 {
			t.Errorf("%d px wide the text goes from %d to %d", w, first, last)
		}
		if last == w-21 {
			most++
		}
	}
	if most < 3 {
		t.Errorf("only %d of 6 end in a letter", most)
	}
	// From the right it is the start that is cut off; the padding stays where it is.
	if first, last := ink("60px;direction:rtl"); first != 8 || last < 36 || last > 39 {
		t.Errorf("from the right the text goes from %d to %d", first, last)
	}
}
