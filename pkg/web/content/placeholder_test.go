package content

import (
	"math"
	"testing"

	"godeep/pkg/web/dom"
)

// In an empty field the caret stands where text would begin, whatever the
// placeholder is made of.
func TestCaretBeforePlaceholder(t *testing.T) {
	const own = `style="font:16px Arial;border:0;padding:0;width:200px;display:block;`
	p := loadHTML(t, `<body style="margin:0">
<input id=a `+own+`" placeholder="Search 漢字 or type → an address 😀 here"><input id=b `+own+`">
<textarea id=c `+own+`height:90px" placeholder="A long text that goes on over some lines of the box"></textarea><textarea id=d `+own+`height:90px"></textarea>
<input id=e `+own+`text-align:center" placeholder="two words 漢字"><input id=f `+own+`text-align:center">
<input id=g dir=rtl `+own+`" placeholder="שלום abc"><input id=h dir=rtl `+own+`">`)
	at := func(id string) (x, y, h float64) {
		n := p.Doc.ByID(id)
		b := layoutOf(t, p, n)
		return b[0], b[1], b[2]
	}
	for _, two := range []string{"ab", "cd", "ef", "gh"} {
		x, y, h := at(two[:1])
		x1, y1, h1 := at(two[1:])
		if math.Abs(x-x1) > 0.01 || math.Abs(y-y1) > 0.01 || math.Abs(h-h1) > 3 {
			t.Errorf("%s: the caret is at %v %v %v, without a placeholder at %v %v %v", two, x, y, h, x1, y1, h1)
		}
	}
}

// layoutOf is where the caret of n is in it when n has the focus.
func layoutOf(t *testing.T, p *Page, n *dom.Node) [3]float64 {
	t.Helper()
	p.LayoutBox(800, n)
	b := p.boxIndex().Box(n)
	if b == nil {
		t.Fatal("no box")
	}
	return [3]float64{b.CaretX - b.X, b.CaretY - b.Y, b.CaretH}
}
