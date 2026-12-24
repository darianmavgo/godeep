package content

import (
	"fmt"
	"image"
	"strings"
	"testing"
)

// The colors wanted are what Chrome shows, every twelve pixels.
func TestSVGMasks(t *testing.T) {
	const page = `<!doctype html><style>body{margin:0;background:#eee}svg{position:absolute}.f{width:100%;height:100%;left:0;top:0}</style>
<svg style="left:0;top:0" width=60 height=60 viewBox="0 0 60 60"><mask id=a x=0 y=0 width=60 height=60 maskUnits=userSpaceOnUse><path d="M0 0H60V30H0z" fill="white"/><path d="M0 30H60V60H0z" fill="#808080"/></mask><g mask="url(#a)"><rect width=60 height=60 fill="#c02020"/><circle cx=30 cy=30 r=10 fill="#2020c0"/></g></svg>
<svg style="left:60px;top:0" width=60 height=60 viewBox="0 0 60 60"><mask id=b mask-type="alpha" style="mask-type:alpha"><path d="M0 0H60V30H0z" fill="black"/></mask><g mask="url(#b)"><rect width=60 height=60 fill="#c02020"/></g></svg>
<svg style="left:120px;top:0" width=60 height=60 viewBox="0 0 60 60"><mask id=c1><rect width=60 height=60 fill="white"/><circle cx=30 cy=30 r=15 fill="black"/></mask><clipPath id=c2><rect width=30 height=60 /></clipPath><g clip-path="url(#c2)"><g mask="url(#c1)"><rect width=60 height=60 fill="#20a020"/></g></g></svg>
<div style="position:absolute;left:180px;top:0;width:90px;height:30px;overflow:hidden"><svg class=f><defs><mask id=d><rect x=0 y=0 width="100%" height="100%" fill=white /><rect x="50%" y="50%" width="25%" height="50%" fill=black /></mask></defs><rect width="100%" height="100%" fill="#2040a0" opacity=".5"/><rect width="100%" height="100%" fill="#ffffff" mask="url(#d)"/></svg></div>
<svg style="left:180px;top:30px" width=60 height=30 viewBox="0 0 60 30"><mask id=e></mask><rect width=30 height=30 fill="red" mask="url(#e)"/><rect x=30 width=30 height=30 fill="blue" mask="url(#nope)"/></svg>
<svg style="left:0;top:60px" width=60 height=60 viewBox="0 0 120 120"><defs><g id=u><mask id=m2><rect width=30 height=30 fill="#fff"/></mask><rect width=60 height=60 fill="#a0a020" mask="url(#m2)"/></g></defs><use href="#u"/><use href="#u" x=60 y=60 /></svg>
<svg style="left:60px;top:60px" width=60 height=60 viewBox="0 0 60 60"><mask id=n1><rect width=60 height=30 fill="#fff"/></mask><mask id=n2><rect width=30 height=60 fill="#fff" mask="url(#n1)"/></mask><rect width=60 height=60 fill="#602080" mask="url(#n2)"/></svg>
<svg style="left:120px;top:60px" width=60 height=60><line x1="0%" y1="50%" x2="100%" y2="50%" stroke="#000" stroke-width=10 /><circle cx="50%" cy="50%" r="20%" fill="#f00"/></svg>
`
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.org/", page, Options{ViewportWidth: 300})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	dst := image.NewNRGBA(image.Rect(0, 0, 300, 120))
	p.RenderViewport(dst, 1, nil)
	for y, row := range []string{
		"c02020 c02020 c02020 c02020 c02020 c02020 c02020 c02020 c02020 c02020 20a020 20a020 eeeeee eeeeee eeeeee ffffff ffffff ffffff ffffff ffffff ffffff ffffff eeeeee",
		"c02020 c02020 c02020 c02020 c02020 c02020 c02020 c02020 c02020 c02020 20a020 20a020 eeeeee eeeeee eeeeee ffffff ffffff ffffff ffffff 8797c7 8797c7 ffffff eeeeee",
		"d78787 d78787 8787d7 d78787 d78787 eeeeee eeeeee eeeeee eeeeee eeeeee 20a020 eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee 0000ff 0000ff 0000ff eeeeee eeeeee eeeeee",
		"d78787 d78787 d78787 d78787 d78787 eeeeee eeeeee eeeeee eeeeee eeeeee 20a020 20a020 eeeeee eeeeee eeeeee eeeeee eeeeee 0000ff 0000ff 0000ff eeeeee eeeeee eeeeee",
		"d78787 d78787 d78787 d78787 d78787 eeeeee eeeeee eeeeee eeeeee eeeeee 20a020 20a020 eeeeee eeeeee eeeeee eeeeee eeeeee 0000ff 0000ff 0000ff eeeeee eeeeee eeeeee",
		"a0a020 eeeeee eeeeee eeeeee eeeeee 602080 602080 eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee",
		"eeeeee eeeeee eeeeee eeeeee eeeeee 602080 602080 eeeeee eeeeee eeeeee eeeeee eeeeee ff0d0d eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee",
		"eeeeee eeeeee a0a020 a0a020 eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee 000000 f80000 ff0000 000000 000000 eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee",
		"eeeeee eeeeee a0a020 a0a020 eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee",
		"eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee eeeeee",
	} {
		for x, want := range strings.Fields(row) {
			got := dst.NRGBAAt(12*x+6, 12*y+6)
			var w [3]int
			fmt.Sscanf(want, "%02x%02x%02x", &w[0], &w[1], &w[2])
			if off := max(w[0]-int(got.R), int(got.R)-w[0], w[1]-int(got.G), int(got.G)-w[1], w[2]-int(got.B), int(got.B)-w[2]); off > 8 { // edges of circles are smoothed a little differently
				t.Errorf("at %d, %d: %02x%02x%02x, want %s", 12*x+6, 12*y+6, got.R, got.G, got.B, want)
			}
		}
	}
}
