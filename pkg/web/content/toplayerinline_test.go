package content

import "testing"

// What is in the top layer, and what is fixed, goes by the window, also in an inline element
// that holds other absolute ones.
func TestTopLayerInInline(t *testing.T) {
	p, err := LoadHTML(t.Context(), "http://x/", `<!doctype html><style>[id]{position:absolute;margin:0;border:0;padding:0;inset:20px auto auto 50px;width:30px;height:10px}</style>
<div style="position:relative;margin:100px">te <span style="position:relative">xt<div popover=manual id=a></div><div id=b style="position:fixed"></div></span></div>
<script>a.showPopover()</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.SetViewport(800, 600)
	p.LayoutBox(800, nil)
	for _, id := range []string{"a", "b"} {
		if x, y, _, _, _ := p.Rect(p.Doc.ByID(id)); x != 50 || y != 20 {
			t.Errorf("%s is at %v, %v", id, x, y)
		}
	}
}
