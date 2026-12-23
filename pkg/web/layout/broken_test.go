package layout

import (
	"testing"

	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

func breakAll(n *dom.Node) {
	if n.Tag == "img" {
		n.State |= dom.Broken
	}
	for _, c := range n.Children {
		breakAll(c)
	}
}

// texts are the words in b, in order.
func texts(b *Box, out *[]string) {
	for _, ln := range b.Lines {
		for _, r := range ln.Runs {
			if r.Text != "" {
				*out = append(*out, r.Text)
			}
			if r.Box != nil {
				texts(r.Box, out)
			}
		}
	}
	for _, c := range b.Children {
		texts(c, out)
	}
}

func icons(b *Box, out *[]*Box) {
	if b.Node != nil && b.Node.Tag == "::broken" {
		*out = append(*out, b)
	}
	for _, ln := range b.Lines {
		for _, r := range ln.Runs {
			if r.Box != nil {
				icons(r.Box, out)
			}
		}
	}
	for _, c := range b.Children {
		icons(c, out)
	}
}

// What stands for a picture that failed is what Chromium shows.
func TestBrokenPictures(t *testing.T) {
	for _, c := range []struct {
		name, img string
		text      string
		icons     int
	}{
		{"text", `<img src=x alt=x>`, "x", 1},
		{"text and size", `<img src=x alt=Me width=50 height=50>`, "Me", 1},
		{"no text", `<img src=x>`, "", 1},
		{"empty text", `<img src=x alt="">`, "", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc, styles := styled(t, `<!doctype html><div id=d style="width:300px">`+c.img+`</div>`)
			breakAll(doc)
			d := Layout(doc, styles, nil, skia.NewFonts(), 800).ByID("d")
			var words []string
			var marks []*Box
			texts(d, &words)
			icons(d, &marks)
			if len(marks) != c.icons || c.text != "" && (len(words) != 1 || words[0] != c.text) || c.text == "" && len(words) > 0 {
				t.Fatalf("%d icons, text %q", len(marks), words)
			}
			if c.icons == 1 && (marks[0].W != BrokenIcon || marks[0].Y != d.Y) {
				t.Errorf("the icon is %v wide at %v, in a box at %v", marks[0].W, marks[0].Y, d.Y)
			}
			if d.H > 25 { // the text is beside the icon, not under it
				t.Errorf("%v high", d.H)
			}
		})
	}
	doc, styles := styled(t, `<!doctype html><img id=i src=x width=100 height=50>`)
	breakAll(doc)
	if b := Layout(doc, styles, nil, skia.NewFonts(), 800).ByID("i"); b == nil || b.W != 100 || b.H != 50 || len(b.Children) > 0 {
		t.Errorf("one with a size and no text: %+v", b)
	}
}
