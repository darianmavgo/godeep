package content

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// The ranges in CSS.highlights are drawn as ::highlight() says, and again when they or
// the document change. With LIGHTS_PICTURES it leaves the picture in that folder, to
// lay beside Chromium's.
func TestHighlightsDrawn(t *testing.T) {
	src, err := os.ReadFile("testdata/lights.html")
	if err != nil {
		t.Fatal(err)
	}
	p, err := LoadHTML(t.Context(), "https://a.test/", string(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	draws := func() *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, 720, 420))
		draw.Draw(img, img.Rect, image.White, image.Point{}, draw.Src)
		p.RenderViewport(img, 1, nil)
		return img
	}
	img := draws()
	if dir := os.Getenv("LIGHTS_PICTURES"); dir != "" {
		f, err := os.Create(filepath.Join(dir, "lights-gomium.png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	// back is the color that has most of the text line of an element with an id.
	back := func(img *image.NRGBA, id, word string) color.NRGBA {
		t.Helper()
		s, err := p.EvalV8(t.Context(), `(() => { const n = document.getElementById("`+id+`").firstChild, r = new Range(), i = n.data.indexOf("`+word+`"); r.setStart(n, i); r.setEnd(n, i + 1); const b = r.getBoundingClientRect(); return [b.x + 1, b.y + 1].map(Math.round).join(" "); })()`)
		if err != nil {
			t.Fatal(err)
		}
		var x, y int
		if _, err := fmt.Sscan(s, &x, &y); err != nil {
			t.Fatal(s, err)
		}
		return img.NRGBAAt(x, y)
	}
	yellow, cyan, white := color.NRGBA{255, 255, 0, 255}, color.NRGBA{0, 255, 255, 255}, color.NRGBA{255, 255, 255, 255}
	is := func(img *image.NRGBA, id, word string, want color.NRGBA) {
		t.Helper()
		if got := back(img, id, word); got != want {
			t.Errorf("%q in %s is on %v, not on %v", word, id, got, want)
		}
	}
	is(img, "a", "two", yellow)
	is(img, "a", "One", white)
	is(img, "b", "Low", cyan)
	is(img, "b", "of them", cyan) // priority 1 over the later one
	is(img, "b", "together", color.NRGBA{255, 192, 203, 255})
	is(img, "outer", "outer", color.NRGBA{144, 238, 144, 255})
	lined := false // the line under it, as thick and blue as its rule says
	for y := range img.Rect.Dy() {
		lined = lined || img.NRGBAAt(14, y) == color.NRGBA{0, 0, 255, 255} && img.NRGBAAt(14, y+2) == color.NRGBA{0, 0, 255, 255}
	}
	if !lined {
		t.Error("a highlight has not its blue line")
	}
	run := func(code string) *image.NRGBA {
		t.Helper()
		if _, err := p.EvalV8(t.Context(), code); err != nil {
			t.Fatal(err)
		}
		return draws()
	}
	img = run(`CSS.highlights.get("back").add(find("a", "One")); low.priority = -1; 0`)
	is(img, "a", "One", yellow)
	is(img, "b", "of them", color.NRGBA{255, 192, 203, 255})
	img = run(`document.getElementById("a").firstChild.insertData(0, "New "); 0`) // the ranges go along
	is(img, "a", "New", yellow)                                                   // it begins at 0, before what is put there
	is(img, "a", "two", yellow)
	is(img, "a", "three", white)
	is(img, "a", "One", yellow)
	img = run(`document.querySelector("style").append("::highlight(back) { background-color: cyan }"); 0`)
	is(img, "a", "One", cyan)
	img = run(`CSS.highlights.delete("back"); 0`)
	is(img, "a", "One", white)
}
