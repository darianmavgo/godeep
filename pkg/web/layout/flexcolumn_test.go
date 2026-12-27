package layout

import (
	"fmt"
	"strings"
	"testing"
)

// The places and heights of the items of containers that are 100 px high, as
// Chrome has them. Each row is 20 px.
func TestSqueezedItems(t *testing.T) {
	const col, rows = "display:flex;flex-direction:column;height:100px", "<p>1<p>2<p>3<p>4<p>5<p>6<p>7<p>8"
	for _, c := range []struct{ css, html, want string }{
		{col, "<div>a</div><div style='flex:1;overflow:auto;min-height:0'>" + rows + "</div><div>b</div>", "0+20 20+60 80+20"},
		{col, "<div>a</div><div style='overflow:auto'>" + rows + "</div><div>b</div>", "0+20 20+60 80+20"},
		{col, "<div>a</div><div style='flex:1'>" + rows + "</div><div>b</div>", "0+20 20+160 180+20"},
		{col, "<div style='flex:1'><p>1<p>2</div><div style='flex:1'>b</div>", "0+50 50+50"},
		{col, "<div style='flex:1 1 auto'><p>1<p>2</div><div style='flex:1 1 auto'>b</div>", "0+60 60+40"},
		{col, "<div style='height:100px'>a</div><div style='height:100px'>b</div>", "0+50 50+50"},
		{col, "<div style='height:80px;flex-shrink:0'>a</div><div style='height:80px;flex-shrink:0'>b</div>", "0+80 80+80"},
		{col, "<div style='flex-basis:40px'>a</div><div style='flex:2 0 0;max-height:30px'>b</div><div style='flex:1 0 0'>c</div>", "0+40 40+30 70+30"},
		{col + ";height:auto;max-height:100px", "<div>a</div><div style='overflow:auto'>" + rows + "</div>", "0+20 20+80"},
		{col + ";height:auto;min-height:100px;justify-content:center", "<div>a</div>", "40+20"},
		{col + ";gap:10px", "<div>a</div><div style='flex:1;margin:5px 0'>b</div>", "0+20 35+60"},
		{"display:flex;height:30px", "<div>" + rows + "</div><div style='display:flex;align-items:center'><i style='display:block;height:50px'></i></div><div style='min-height:45px'>c</div><div style='align-self:center'><p>1<p>2</div>", "0+30 0+30 0+45 -5+40"},
		{"display:flex;max-height:30px", "<div>" + rows + "</div>", "0+30"},
		{"display:flex;flex-wrap:wrap;height:30px", "<div>" + rows + "</div>", "0+160"},
		{"display:grid;grid-template:30px 30px/50px 50px", "<div>" + rows + "</div><div>b</div><div>c</div>", "0+30 0+30 30+30"},
		{"display:grid;height:100px;grid-template-rows:auto 1fr auto", "<div>a</div><div style='overflow:auto'>" + rows + "</div><div>b</div>", "0+20 20+60 80+20"},
		{"display:grid;height:100px;grid-template:\"a a\" 30px \"b c\"/1fr 1fr", "<div style='grid-area:a'>a</div><div style='grid-area:b'>b</div><div style='grid-area:c'>c</div>", "0+30 30+70 30+70"},
	} {
		doc, styles := styled(t, `<!DOCTYPE html><style>body,p{margin:0;font:14px/20px Arial}</style><div id=a style='`+c.css+`'>`+c.html+`</div>`)
		root := Layout(doc, styles, nil, nil, 400)
		var got []string
		for _, b := range findBoxByID(root, "a").Children {
			got = append(got, fmt.Sprintf("%g+%g", b.Y, b.H))
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%s: %s\n%s, want %s", c.css, c.html, s, c.want)
		}
	}
}

// A column whose content is higher than itself, here since it is to be laid out as if it
// were empty, shares out its height anew once the row around it has made it higher, and
// doesn't add to what its items have. The numbers are Chromium's.
func TestStretchedContainedColumn(t *testing.T) {
	const col = "display:flex;flex-direction:column;flex:auto;"
	for _, c := range []struct{ css, want string }{
		{"contain:size", "0+27 27+73"},
		{"contain:layout size style", "0+27 27+73"},
		{"", "0+27 27+73"},
	} {
		doc, styles := styled(t, `<!DOCTYPE html><style>body{margin:0}</style><div style="display:flex;height:100px"><div style="`+col+c.css+`"><div id=a style="`+col+`overflow:hidden"><div style="flex:none;height:27px"></div><div style="flex:auto"></div></div></div></div>`)
		var got []string
		for _, b := range findBoxByID(Layout(doc, styles, nil, nil, 400), "a").Children {
			got = append(got, fmt.Sprintf("%g+%g", b.Y, b.H))
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%q: %s, want %s", c.css, s, c.want)
		}
	}
}

// align-content places what is in an item that is a block, an inline element that has
// become one too, and also if the box around it makes it higher. The numbers are
// Chromium's.
func TestAlignContentInItems(t *testing.T) {
	for _, c := range []struct {
		html string
		want float64
	}{
		{`<div style="display:flex;align-items:center;height:22px"><span id=a style="height:inherit;align-content:center">x</span></div>`, 4},
		{`<div style="display:flex;height:22px"><span id=a style="align-content:center">x</span></div>`, 4},
		{`<div style="display:flex;flex-direction:column;height:22px"><span id=a style="flex:1;align-content:center">x</span></div>`, 4},
		{`<div style="display:flex;flex-direction:column;height:22px"><div id=a style="flex:1;align-content:end"><p style="margin:0">x</p></div></div>`, 8},
		{`<div style="display:grid;height:22px"><span id=a style="align-content:center">x</span></div>`, 4},
		{`<div style="display:flex;min-height:22px"><span id=a style="align-content:end">x</span></div>`, 8},
	} {
		doc, styles := styled(t, `<!DOCTYPE html><style>body{margin:0;font:12px/14px Arial}</style>`+c.html)
		b := Layout(doc, styles, nil, nil, 400).ByID("a")
		if b.H != 22 {
			t.Errorf("%s: %g high", c.html, b.H)
		}
		for len(b.Lines) == 0 {
			b = b.Children[0]
		}
		if got := b.Lines[0].Y; got != c.want {
			t.Errorf("%s: the text is at %g, want %g", c.html, got, c.want)
		}
	}
}
