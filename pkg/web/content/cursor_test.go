package content

import "testing"

func TestCursorOf(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html><style>body{margin:0;font:16px/20px Arial}div{height:20px;width:200px}</style>
<div style="cursor:grab">x</div><div style="cursor:url(a.png) 2 2, -webkit-zoom-in"><b>x</b></div><div style="cursor:not-allowed"><a href=/>x</a></div>
<div>word</div><div style="cursor:default">word</div><div contenteditable>x</div><div style="cursor:bogus">x</div>
<div style="cursor:move"><button style="width:50px;height:20px">x</button></div>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for i, want := range []struct {
		x, y   float64
		cursor string
	}{
		{100, 10, "grab"}, {3, 30, "zoom-in"}, {100, 50, "not-allowed"}, {3, 50, "pointer"}, {8, 70, "text"}, {150, 70, "default"},
		{8, 90, "default"}, {100, 110, "text"}, {150, 130, "default"}, {100, 150, "move"}, {25, 150, "default"},
	} {
		if _, got := p.HoverInfo(want.x, want.y); got != want.cursor {
			t.Errorf("%d: the cursor at %v, %v is %q, want %q", i, want.x, want.y, got, want.cursor)
		}
	}
}

// TestResizeByCorner has the sizes that Chromium's rules give
// (PaintLayerScrollableArea::Resize); they aren't measured in it.
func TestResizeByCorner(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html><style>body{margin:0}div{position:absolute;left:0;top:0;width:100px;height:60px;padding:10px;border:1px solid;overflow:auto}</style>
<div id=a style="color: red; resize:both; width:100px"></div><div id=b style="top:200px;resize:vertical"></div><div id=c style="top:400px;resize:both;overflow:visible"></div>
<textarea id=d style="position:absolute;left:300px;top:0;width:100px;height:60px;box-sizing:border-box"></textarea>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, c := range []struct {
		id, cursor, style string
		x, y              float64
	}{
		{"a", "se-resize", "color: red; resize:both; width: 130px; height: 80px;", 115, 75},
		{"b", "ns-resize", "top:200px; resize:vertical; height: 80px;", 115, 275},
		{"c", "default", "top:400px;resize:both;overflow:visible", 115, 475},
		{"d", "se-resize", "position:absolute; left:300px; top:0; width: 130px; height: 80px; box-sizing:border-box;", 394, 54},
	} {
		if _, got := p.HoverInfo(c.x, c.y); got != c.cursor {
			t.Errorf("the cursor at the corner of %s is %q, want %q", c.id, got, c.cursor)
		}
		p.Press(c.x, c.y, nil)
		p.MouseMove(c.x+10, c.y+5)
		p.MouseMove(c.x+30, c.y+20)
		p.Release(c.x+30, c.y+20, nil)
		if got := p.Doc.ByID(c.id).Get("style"); got != c.style {
			t.Errorf("%s has the style %q, want %q", c.id, got, c.style)
		}
	}
}
