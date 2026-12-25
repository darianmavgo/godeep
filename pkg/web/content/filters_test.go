package content

import (
	"image"
	"image/color"
	"os"
	"testing"
)

// The filters of testdata/filters.html give the colors that Chromium 162 gives.
func TestSVGFilters(t *testing.T) {
	page, err := os.ReadFile("testdata/filters.html")
	if err != nil {
		t.Fatal(err)
	}
	p := loadHTML(t, string(page))
	img := image.NewNRGBA(image.Rect(0, 0, 800, 900))
	p.SetViewport(800, 900)
	p.Layout(800)
	p.RenderViewport(img, 1, nil)
	for _, c := range []struct {
		x, y int
		want color.NRGBA
	}{
		{40, 60, color.NRGBA{249, 178, 178, 255}},
		{72, 60, color.NRGBA{238, 50, 50, 255}},
		{104, 82, color.NRGBA{253, 226, 226, 255}},
		{218, 50, color.NRGBA{78, 78, 78, 255}},
		{250, 76, color.NRGBA{154, 154, 154, 255}},
		{335, 60, color.NRGBA{255, 255, 255, 255}},
		{335, 94, color.NRGBA{194, 187, 225, 255}},
		{296, 96, color.NRGBA{238, 236, 247, 255}},
		{487, 72, color.NRGBA{210, 210, 255, 255}},
		{592, 50, color.NRGBA{255, 165, 0, 255}},
		{560, 50, color.NRGBA{255, 228, 177, 255}},
		{645, 90, color.NRGBA{0, 0, 0, 255}},
		{40, 150, color.NRGBA{232, 231, 224, 255}},
		{80, 180, color.NRGBA{235, 190, 230, 255}},
		{200, 170, color.NRGBA{128, 0, 128, 255}},
		{170, 150, color.NRGBA{255, 255, 255, 255}},
		{440, 170, color.NRGBA{252, 180, 255, 255}},
		{490, 170, color.NRGBA{220, 214, 153, 255}},
		{560, 150, color.NRGBA{255, 0, 0, 255}},
		{585, 160, color.NRGBA{255, 255, 255, 255}},
		{605, 160, color.NRGBA{0, 128, 0, 255}},
		{620, 195, color.NRGBA{255, 0, 0, 255}},
		{14, 350, color.NRGBA{254, 177, 177, 255}},
		{60, 350, color.NRGBA{129, 0, 126, 255}},
		{150, 350, color.NRGBA{133, 77, 199, 255}},
		{200, 350, color.NRGBA{232, 77, 99, 255}},
		{270, 350, color.NRGBA{161, 77, 171, 255}},
		{318, 350, color.NRGBA{255, 202, 202, 255}},
		{350, 350, color.NRGBA{208, 0, 46, 255}},
		{500, 360, color.NRGBA{255, 255, 255, 255}},
		{600, 280, color.NRGBA{251, 2, 2, 255}},
		{622, 280, color.NRGBA{123, 66, 66, 255}},
		{544, 234, color.NRGBA{255, 34, 34, 255}},
	} {
		got := color.NRGBAModel.Convert(img.At(c.x, c.y)).(color.NRGBA)
		for _, d := range [3]int{int(got.R) - int(c.want.R), int(got.G) - int(c.want.G), int(got.B) - int(c.want.B)} {
			if d < -4 || d > 4 {
				t.Errorf("%d, %d is %v, want %v", c.x, c.y, got, c.want)
				break
			}
		}
	}
}
