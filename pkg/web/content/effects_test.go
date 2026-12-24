package content

import (
	"fmt"
	"testing"
)

// TestEffects looks at points of boxes that Chromium 149 paints alike: round
// corners that aren't, a picture as a border, turns in space and the light and
// dark colors of a drawing.
func TestEffects(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html><style>body{margin:0;background:#fff}body>div{position:absolute;box-sizing:border-box}.in{width:100%;height:100%;background:#00f}</style>
<div style="left:10px;top:10px;width:80px;height:40px;background:#f00;border-radius:50%"></div>
<div style="left:110px;top:10px;width:80px;height:40px;background:#f00;border-radius:40px 0 0 0/10px 0 0 0"></div>
<div style="left:210px;top:10px;width:80px;height:40px;border:10px solid #000;border-image:linear-gradient(90deg,#f00 50%,#00f 50%) 1"></div>
<div style="left:10px;top:70px;width:80px;height:60px;perspective:100px"><div class=in style="transform:rotateY(60deg)"></div></div>
<div style="left:110px;top:70px;width:80px;height:60px;transform-style:preserve-3d;transform:rotateY(180deg)"><div style="position:absolute;inset:0;background:#f00;backface-visibility:hidden"></div><div style="position:absolute;inset:0;background:#0f0;backface-visibility:hidden;transform:rotateY(180deg)"></div></div>
<div style="left:210px;top:70px;width:80px;height:60px;transform-style:preserve-3d;transform:rotateY(90deg)"><div style="position:absolute;inset:0;background:#f0f;transform:rotateY(-90deg)"></div></div>
<div style="left:10px;top:150px;width:80px;height:60px;transform-style:preserve-3d"><div style="position:absolute;inset:0;background:#0f0;transform:translateZ(10px)"></div><div style="position:absolute;inset:0;background:#f00;transform:translateZ(5px)"></div></div>
<div style="left:110px;top:150px;width:80px;height:60px;columns:2;column-gap:10px;column-rule:4px solid #f00;font-size:10px;column-fill:auto"><div style="height:60px"></div><div style="height:60px"></div></div>
<div style="left:210px;top:150px;width:80px;height:60px;color-scheme:dark"><svg width=80 height=60 style="fill:light-dark(#f00,#0f0)"><rect width=80 height=60 /></svg></div>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := renderPage(p)
	for _, c := range []struct {
		x, y int
		want string
	}{
		{14, 18, "ffffff"}, {24, 18, "ff0000"}, {84, 30, "ff0000"}, {115, 12, "ffffff"}, {115, 20, "ff0000"},
		{215, 15, "ff0000"}, {285, 45, "0000ff"}, {250, 30, "ffffff"},
		{22, 60, "0000ff"}, {60, 85, "0000ff"}, {70, 100, "ffffff"}, {150, 100, "00ff00"}, {250, 100, "ff00ff"},
		{50, 180, "00ff00"}, {149, 180, "ff0000"}, {145, 180, "ffffff"}, {155, 180, "ffffff"}, {250, 180, "00ff00"},
	} {
		at := img.NRGBAAt(c.x, c.y)
		if got := fmt.Sprintf("%02x%02x%02x", at.R, at.G, at.B); got != c.want {
			t.Errorf("%d,%d: %s, want %s", c.x, c.y, got, c.want)
		}
	}
}
