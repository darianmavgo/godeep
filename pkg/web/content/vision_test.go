package content

import (
	"image"
	"testing"
)

// The colors are those of Chromium 162's own screenshots.
func TestVision(t *testing.T) {
	p := loadHTML(t, `<!DOCTYPE html><style>body{margin:0;background:#fff}div{position:absolute;top:0;width:40px;height:40px}</style><div style="left:0;background:#f00"></div><div style="left:40px;background:#0f0"></div><div style="left:80px;background:#00f"></div><div style="left:120px;background:#c86432"></div><div style="left:160px;background:#336699"></div><div style="left:200px;background:#000"></div>`)
	at := [10]int{20, 60, 100, 140, 180, 220, 239, 241, 243, 260}
	all := map[string][10][3]int{
		"":                {{255, 0, 0}, {0, 255, 0}, {0, 0, 255}, {200, 100, 50}, {51, 102, 153}, {0, 0, 0}, {0, 0, 0}, {255, 255, 255}, {255, 255, 255}, {255, 255, 255}},
		"blurredVision":   {{255, 0, 0}, {0, 255, 0}, {0, 0, 255}, {200, 99, 50}, {50, 102, 153}, {0, 0, 0}, {172, 172, 172}, {224, 224, 224}, {249, 249, 249}, {255, 255, 255}},
		"reducedContrast": {{255, 187, 187}, {187, 255, 187}, {187, 187, 255}, {255, 207, 192}, {192, 208, 233}, {187, 187, 187}, {187, 187, 187}, {255, 255, 255}, {255, 255, 255}, {255, 255, 255}},
		"achromatopsia":   {{127, 127, 127}, {220, 220, 220}, {76, 76, 76}, {128, 128, 128}, {99, 99, 99}, {0, 0, 0}, {0, 0, 0}, {255, 255, 255}, {255, 255, 255}, {255, 255, 255}},
		"deuteranopia":    {{163, 144, 0}, {239, 214, 58}, {0, 61, 251}, {152, 137, 48}, {66, 95, 152}, {0, 0, 0}, {0, 0, 0}, {255, 255, 255}, {255, 255, 255}, {255, 255, 255}},
		"protanopia":      {{109, 95, 0}, {255, 229, 0}, {0, 89, 255}, {128, 114, 44}, {80, 104, 155}, {0, 0, 0}, {0, 0, 0}, {255, 255, 255}, {255, 255, 255}, {255, 255, 255}},
		"tritanopia":      {{255, 0, 16}, {0, 247, 217}, {0, 107, 150}, {219, 79, 89}, {0, 114, 120}, {0, 0, 0}, {0, 0, 0}, {255, 255, 255}, {255, 255, 255}, {255, 255, 255}},
	}
	for name, want := range all {
		p.Emulate(&Emulation{Vision: name})
		dst := image.NewNRGBA(image.Rect(0, 0, 280, 60))
		p.RenderViewport(dst, 1, nil)
		check := func(how string) {
			for i, x := range at {
				c := dst.NRGBAAt(x, 20)
				for k, v := range [3]uint8{c.R, c.G, c.B} {
					if d := int(v) - want[i][k]; d < -4 || d > 4 {
						t.Errorf("%s %s: %v at %d, want %v", name, how, c, x, want[i])
						break
					}
				}
			}
		}
		check("whole")
		p.PaintPart(dst, 1, image.Rect(100, 0, 260, 60))
		check("a part again")
	}
	if Vision("") || Vision("x") || !Vision("tritanopia") {
		t.Error("Vision")
	}
}
