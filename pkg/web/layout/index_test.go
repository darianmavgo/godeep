package layout

import (
	"testing"

	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

// The index must give every element the rectangle the plain search gives.
func TestIndexMatchesNodeRect(t *testing.T) {
	doc, styles := styled(t, `<body><p id=a>one <b>two <i>three</i></b> <button>go <u>now</u></button></p>
<span>x<div>block <em>in inline</em></div>y</span>
<span style="position:relative">rel<span style="position:absolute;left:300px;top:200px">abs <s>out</s></span></span>
<div style="display:flex"><span>flex <b>item</b></span><img width=20 height=10></div>
<div style="display:none">none <b>of it</b></div><span></span></body>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 800)
	ix := NewIndex(root)
	n := 0
	var walk func(*dom.Node)
	walk = func(e *dom.Node) {
		x, y, w, h, ok := NodeRect(root, e)
		x2, y2, w2, h2, ok2 := ix.NodeRect(e)
		if x != x2 || y != y2 || w != w2 || h != h2 || ok != ok2 {
			t.Errorf("%s %q: index %v,%v %vx%v %v, search %v,%v %vx%v %v", e.Tag, e.Text, x2, y2, w2, h2, ok2, x, y, w, h, ok)
		}
		if ok {
			n++
		}
		for _, c := range e.Children {
			walk(c)
		}
	}
	walk(doc)
	if n < 15 {
		t.Errorf("only %d nodes had a rectangle", n)
	}
}
