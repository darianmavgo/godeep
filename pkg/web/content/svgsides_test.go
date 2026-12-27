package content

import (
	"bytes"
	"image"
	"testing"
)

// The radius and place of a shape can come from a rule, also through a variable, and
// count before its attributes.
func TestShapeSidesOfRules(t *testing.T) {
	const page = `<!doctype html><style>svg{width:200px;height:200px;color:green;stroke-width:8}`
	draw := func(rest string) (*Page, []byte) {
		p, err := LoadHTMLWithOptions(t.Context(), "http://x.test/", page+rest, Options{ViewportWidth: 300, ViewportHeight: 220})
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewNRGBA(image.Rect(0, 0, 300, 220))
		p.RenderViewport(img, 1, nil)
		return p, img.Pix
	}
	_, want := draw(`</style><svg viewBox="-64 -64 128 128"><g><circle cx=4 r=50 fill=none stroke=green /></g></svg>`)
	for name, rest := range map[string]string{
		"a rule":     `circle{r:50px;cx:4px;fill:none;stroke:currentcolor}</style><svg viewBox="-64 -64 128 128"><g><circle r=9 /></g></svg>`,
		"a variable": `circle{r:var(--radius);cx:4px;fill:none;stroke:currentcolor}</style><svg viewBox="-64 -64 128 128" style="--radius:50px"><g><circle/></g></svg>`,
		"its style":  `</style><svg viewBox="-64 -64 128 128" style="--radius:50px"><g><circle cx=4 style="r:var(--radius);fill:none;stroke:green"/></g></svg>`,
	} {
		if _, got := draw(rest); !bytes.Equal(got, want) {
			t.Errorf("%s: drawn otherwise", name)
		}
	}
	p, small := draw(`circle{r:var(--radius);cx:4px;fill:none;stroke:green}</style><svg viewBox="-64 -64 128 128" style="--radius:20px"><g><circle/></g></svg>`)
	if bytes.Equal(small, want) {
		t.Fatal("the radius doesn't count")
	}
	if err := p.EnsureJS(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Runtime.EvalText(`document.querySelector("svg").style.setProperty("--radius", "50px")`, "test"); err != nil {
		t.Fatal(err)
	}
	p.Tick()
	img := image.NewNRGBA(image.Rect(0, 0, 300, 220))
	p.RenderViewport(img, 1, nil)
	if !bytes.Equal(img.Pix, want) {
		t.Error("a script changes the radius: drawn otherwise")
	}
}
