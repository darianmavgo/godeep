package content

import (
	"fmt"
	"image"
	"strings"
	"testing"
)

// Each row has all values of mix-blend-mode beside each other, and the colors
// that Chrome shows for them.
func TestMixBlendMode(t *testing.T) {
	modes := strings.Fields("normal multiply screen overlay darken lighten color-dodge color-burn hard-light soft-light difference exclusion hue saturation color luminosity plus-lighter")
	rows := []struct{ row, under, top, want string }{
		{``, `background:#c86432`, `background:#3296c8`, "3296c8 283b28 d3bfd3 a6764f 326432 c896c8 f9f3e8 000000 4f7fa6 ae6f56 963296 aa84aa 3195c7 c86432 3195c7 c96533 fafafa"},
		{``, `background:#c86432`, `background:#3296c880`, "7d7d7d 774f2d cd9282 b76d40 7d6432 c87d7d e0ab8c 643219 8b716c bb6944 af4b64 b9736e 7c7d7d c86432 7c7d7d c86432 e1af96"},
		{``, `background:#c86432`, `background:#3296c8;opacity:.5`, "7d7d7d 774f2d cd9282 b76d40 7d6432 c87d7d e0ab8d 643219 8b716c bb6944 af4b64 b9736e 7d7c7c c86432 7d7d7d c96432 e1af96"},
		{`isolation:isolate`, ``, `background:#3296c8`, "3296c8 3296c8 3296c8 3296c8 3296c8 3296c8 3296c8 3296c8 3296c8 3296c8 3296c8 3296c8 3296c8 3296c8 3296c8 3296c8 3296c8"},
		{`isolation:isolate`, `background:#c8643280`, `background:#3296c8`, "3296c8 2d6877 82abcd 6c868b 327d7d 7d96c8 95c4d8 194b64 408ab7 70828f 6464af 6e8cb9 3195c7 7d7d7c 3195c7 7e7d7d 96c8e1"},
		{`isolation:isolate`, `background:#c8643280`, `background:#3296c880`, "8aa3af 888d88 b2adb2 a79b91 8a968a afa3af bcbab7 7d7d7d 919da7 a99993 a28aa2 a89ea8 8aa3af af968a 8aa3af b0978a 7d7d7d"},
		{`z-index:1;background:#ffd070`, ``, `background:#3296c8`, "3296c8 327a58 ffece0 ffd8af 329670 ffd0c8 ffffff ffaf49 64d8c1 ffd490 cd3a58 cd7288 a7e2ff ffd070 a8e2ff a97a1a ffffff"},
		{`background:#ffd070`, ``, `background:#3296c8`, "3296c8 327a58 ffece0 ffd8af 329670 ffd0c8 ffffff ffaf49 64d8c1 ffd490 cd3a58 cd7288 a7e2ff ffd070 a8e2ff a97a1a ffffff"},
		{`opacity:.6`, `background:#c86432`, `background:#3296c8`, "84c0de 7e897e e4d8e4 c9ac95 84a284 dec0de fbf8f1 666666 95b2c9 cea899 c084c0 ccb5cc 83bfdd dea284 83bfdd dea284 fcfcfc"},
		{`transform:scaleY(.9);background:#ffd070`, `background:#c8643280`, `background:#3296c8`, "3296c8 093632 edeef7 b6bac7 329651 e39ac8 ffffff 000000 23bade bea995 7f9251 a38071 5ec0f0 e59a4f 5cc0f2 b97027 ffffff"},
		{``, `background:#c86432`, `background:#3296c8;transform:rotate(45deg) scale(1.5)`, "0a589d 52aed1 b8caec 32764f 3296c8 f9ffff e0ebe2 002d91 2e88bd 7c2772 8c8c72 809aa6 3195c7 3195c7 3296c8 fbfbfb fafafa"},
		{``, `background:#c86432`, `background:#3296c8;filter:invert(1)`, "cd6937 a12a0b f4a45e e95316 c86432 cd6937 ffaa40 bb0000 e95316 d8591b 050505 537953 c86432 c86432 c86432 cd6937 ffcd69"},
	}
	var b strings.Builder
	b.WriteString(`<!doctype html><style>body{margin:0}.r{height:20px;position:relative}.r div{position:absolute;top:0;width:20px;height:20px}</style>`)
	for _, r := range rows {
		fmt.Fprintf(&b, `<div class=r style="%s">`, r.row)
		for i, m := range modes {
			fmt.Fprintf(&b, `<div style="left:%dpx;%s"></div><div style="left:%dpx;mix-blend-mode:%s;%s"></div>`, i*20, r.under, i*20, m, r.top)
		}
		b.WriteString("</div>")
	}
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.org/", b.String(), Options{ViewportWidth: 360})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	dst := image.NewNRGBA(image.Rect(0, 0, 360, 20*len(rows)))
	p.RenderViewport(dst, 1, nil)
	for y, r := range rows {
		for x, want := range strings.Fields(r.want) {
			got := dst.NRGBAAt(20*x+10, 20*y+10)
			var w [3]int
			fmt.Sscanf(want, "%02x%02x%02x", &w[0], &w[1], &w[2])
			if off := max(w[0]-int(got.R), int(got.R)-w[0], w[1]-int(got.G), int(got.G)-w[1], w[2]-int(got.B), int(got.B)-w[2]); off > 2 {
				t.Errorf("%s in %q on %q, %s: %02x%02x%02x, want %s", r.top, r.row, r.under, modes[x], got.R, got.G, got.B, want)
			}
		}
	}
}
