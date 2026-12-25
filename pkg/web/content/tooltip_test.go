package content

import "testing"

// The nearest title says what the tooltip says, even if it is empty; in an SVG
// picture it is the first <title> in an element.
func TestTooltip(t *testing.T) {
	p, err := LoadHTML(t.Context(), "http://example.test/", `<!doctype html><style>* { margin: 0 } div, iframe { height: 20px; display: block; border: 0 }</style>
		<div title="outer"><b>in it</b></div>
		<div title="outer"><b title="">none</b></div>
		<div>nothing</div>
		<div title="html"><svg width=100 height=20 style="display:block"><title>  a square </title><rect width=20 height=20 /></svg></div>
		<iframe srcdoc="<!doctype html><style>*{margin:0}</style><p title='in the frame'>text</p>"></iframe>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.LayoutBox(400, nil)
	for _, c := range []struct {
		x, y float64
		want string
	}{{5, 10, "outer"}, {300, 10, "outer"}, {5, 30, ""}, {300, 30, "outer"}, {5, 50, ""}, {10, 70, "a square"}, {150, 70, "html"}, {5, 90, "in the frame"}} {
		if _, got := p.Tooltip(c.x, c.y); got != c.want {
			t.Errorf("at %v, %v: %q, want %q", c.x, c.y, got, c.want)
		}
	}
}
