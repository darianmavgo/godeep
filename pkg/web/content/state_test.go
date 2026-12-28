package content

import (
	"testing"

	"github.com/darianmavgo/gomium/web/dom"
)

// What the mouse is over and what has the focus are styled by :hover, :focus,
// :focus-within and :focus-visible, and by nothing when they are left.
func TestHoverAndFocusStyles(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/", `<!doctype html><style>
body { margin: 0 } div { height: 50px } input { display: block; width: 100px; height: 20px; padding: 0; border: 0 }
#a:hover { background: #ff0000 } #a:hover b { color: #00ff00 } .menu { display: none } #m:hover .menu { display: block; height: 30px }
form:focus-within { background: #0000ff } input:focus { width: 200px } input:focus:not(:focus-visible) { height: 5px }
</style><div id=a><b>x</b></div><div id=m style="height:auto">menu<p class=menu>list</p></div><form><input id=i></form><script>1</script>`, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.LayoutBox(400, nil)
	id := func(s string) *dom.Node { return p.Doc.ByID(s) }
	red := func() bool { return p.Styles[id("a")].Background.R == 255 && p.Styles[id("a")].HasBG }
	if red() {
		t.Error("lit up without the mouse")
	}
	if !p.MouseMove(10, 10) || !red() || p.Styles[id("a").Children[0]].Color.G != 255 {
		t.Error("the mouse is over it, and it isn't lit up")
	}
	if p.MouseMove(300, 11) {
		t.Error("painted again for a move inside the same element")
	}
	_, y, _, h, _ := p.Rect(id("m"))
	if !p.MouseMove(10, y+h/2) || red() {
		t.Error("still lit up after the mouse left")
	}
	if _, _, _, now, _ := p.Rect(id("m")); now < h+30 {
		t.Errorf("the menu doesn't open: %v high, was %v", now, h)
	}
	if !p.MouseLeave() {
		t.Error("the menu doesn't close")
	}
	if _, _, _, now, _ := p.Rect(id("m")); now != h {
		t.Errorf("the menu is still open: %v high, want %v", now, h)
	}
	x, y, _, _, _ := p.Rect(id("i"))
	res := p.Click(x+5, y+5, nil)
	if res.Focus != id("i") {
		t.Fatal("no focus")
	}
	form := id("i").Parent
	if st := p.Styles[id("i")]; st.Width.Value != 200 || st.Height.Value != 20 || p.Styles[form].Background.B != 255 {
		t.Errorf("focused field: %v wide, %v high, form %v", st.Width, st.Height, p.Styles[form].Background)
	}
	if err := p.Runtime.Eval(`document.getElementById("i").blur()`, "blur"); err != nil {
		t.Fatal(err)
	}
	p.ConsumeDOMChanged()
	if st := p.Styles[id("i")]; st.Width.Value != 100 || p.Styles[form].HasBG {
		t.Errorf("still styled as focused: %v wide, form %v, states %b %b", st.Width, p.Styles[form].Background, id("i").State, form.State)
	}
}
