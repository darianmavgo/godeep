package content

import (
	"fmt"
	"image"
	"strings"
	"testing"
)

// The icons of a sheet take the colors and sizes from where a <use> shows
// them. Each row has the colors that Chrome shows at four places of a
// picture.
func TestSVGUse(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.org/", `<!doctype html><style>body{margin:0}svg.s{display:block;float:left;width:20px;height:20px;color:#808080}.red{fill:#f00}.blue{color:#00f}.v{--c:#0a0}.w{--c:#c0c}#hid{position:absolute;width:0;height:0;overflow:hidden}.in{fill:#123456}</style>
<svg id=hid><symbol id=plain viewBox="0 0 10 10"><rect width=10 height=10 /></symbol>
<symbol id=cur viewBox="0 0 10 10" fill="currentColor"><rect width=10 height=10 /></symbol>
<symbol id=var viewBox="0 0 10 10"><rect width=10 height=10 fill="var(--c, #ff0)" /></symbol>
<symbol id=own viewBox="0 0 10 10"><rect class=in width=10 height=10 /></symbol>
<svg id=nest viewBox="0 0 40 40" fill="var(--c, currentcolor)"><rect width=40 height=40 /></svg>
<symbol id=half viewBox="0 0 10 10"><rect width=5 height=10 fill=#f80 /></symbol>
<g id=grp stroke=#0ff><rect x=2 y=2 width=6 height=6 stroke-width=4 /></g></svg>
<svg class=s><use href=#plain class=red /></svg>
<svg class="s red"><use href=#plain /></svg>
<svg class=s><use href=#cur class=blue /></svg>
<svg class=s><use href=#cur /></svg>
<svg class="s v"><use href=#var /></svg>
<svg class=s><use href=#var class=w /></svg>
<svg class=s><use href=#var /></svg>
<svg class=s><use href=#own class=red /></svg>
<svg class="s v"><use href=#nest /></svg>
<svg class="s blue"><use href=#nest /></svg>
<svg class=s viewBox="0 0 40 40"><use href=#plain class=red width=20 height=20 x=20 /></svg>
<svg class=s viewBox="0 0 40 40"><use href=#half width=40 height=40 /></svg>
<svg class=s viewBox="0 0 10 10"><use href=#grp fill=#00f /></svg>
<svg class=s><use href=#plain class=red width=10 height=10 /></svg>
<svg class=s viewBox="0 0 40 40"><g fill=#0a0><use href=#plain opacity=.5 /></g></svg>
<svg class=s viewBox="0 0 40 40"><svg x=20 y=20 width=20 height=20 viewBox="0 0 10 10"><rect width=10 height=5 fill=#f0f /></svg></svg>`, Options{ViewportWidth: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	dst := image.NewNRGBA(image.Rect(0, 0, 600, 40))
	check := func(i int, row string) {
		p.RenderViewport(dst, 1, nil)
		for k, want := range strings.Fields(row) {
			got := dst.NRGBAAt(20*i+[]int{5, 15}[k%2], []int{5, 12}[k/2])
			var w [3]int
			fmt.Sscanf(want, "%02x%02x%02x", &w[0], &w[1], &w[2])
			if off := max(w[0]-int(got.R), int(got.R)-w[0], w[1]-int(got.G), int(got.G)-w[1], w[2]-int(got.B), int(got.B)-w[2]); off > 4 {
				t.Errorf("picture %d, place %d: %02x%02x%02x, want %s", i, k, got.R, got.G, got.B, want)
			}
		}
	}
	for i, row := range []string{
		"ff0000 ff0000 ff0000 ff0000",
		"ff0000 ff0000 ff0000 ff0000",
		"0000ff 0000ff 0000ff 0000ff",
		"808080 808080 808080 808080",
		"00aa00 00aa00 00aa00 00aa00",
		"cc00cc cc00cc cc00cc cc00cc",
		"ffff00 ffff00 ffff00 ffff00",
		"123456 123456 123456 123456",
		"00aa00 00aa00 00aa00 00aa00",
		"808080 808080 808080 808080",
		"ffffff ff0000 ffffff ffffff",
		"ff8800 ffffff ff8800 ffffff",
		"00ffff 00ffff 00ffff 00ffff",
		"ff0000 ffffff ffffff ffffff",
		"7ed47e 7ed47e 7ed47e 7ed47e",
		"ffffff ffffff ffffff ff00ff",
	} {
		check(i, row)
	}
	// A change where it is shown changes the picture.
	if _, err := p.EvalV8(t.Context(), `document.querySelectorAll('.s')[5].firstChild.style.setProperty('--c', '#0f0')`); err != nil {
		t.Fatal(err)
	}
	check(5, "00ff00 00ff00 00ff00 00ff00")
}
