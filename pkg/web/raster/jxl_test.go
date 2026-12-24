package skia

import (
	"fmt"
	"image/color"
	"os"
	"strings"
	"testing"
)

// The pixels are those that Chromium 162 shows.
func TestJXL(t *testing.T) {
	const dir = "../../jxl/testdata/"
	list, err := os.ReadFile(dir + "chromium162.txt")
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]int{
		"conformance_cmyk_layers.jxl": 80,  // needs the table of its CMYK profile
		"lossy_16bit_icc.jxl":         255, // Chromium shows nothing
	}
	for _, line := range strings.Split(strings.TrimSpace(string(list)), "\n") {
		parts := strings.Fields(line)
		b, err := os.ReadFile(dir + parts[0])
		if err != nil {
			t.Fatal(err)
		}
		img, _, err := Decode(b)
		if len(parts) == 2 {
			if err == nil {
				t.Errorf("%s: Chromium can't read it", parts[0])
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", parts[0], err)
			continue
		}
		r := img.Bounds()
		if got := fmt.Sprintf("%dx%d", r.Dx(), r.Dy()); got != parts[1] {
			t.Errorf("%s: %s, want %s", parts[0], got, parts[1])
			continue
		}
		most := 0
		for k, p := range parts[2:] {
			var w [4]int
			fmt.Sscanf(p, "%d,%d,%d,%d", &w[0], &w[1], &w[2], &w[3])
			i := (k*7919 + 13) * 104729 % (r.Dx() * r.Dy())
			c := color.NRGBAModel.Convert(img.At(r.Min.X+i%r.Dx(), r.Min.Y+i/r.Dx())).(color.NRGBA)
			for j, v := range [4]int{int(c.R), int(c.G), int(c.B), int(c.A)} {
				d := v - w[j]
				if j < 3 { // a canvas keeps less of colors that are seen through
					d = d * w[3] / 255
				}
				most = max(most, d, -d)
			}
		}
		if most > max(2, known[parts[0]]) {
			t.Errorf("%s: a pixel is %d off", parts[0], most)
		}
	}
}
