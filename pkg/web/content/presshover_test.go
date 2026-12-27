package content

import "testing"

// TestPressOnHovered: a press goes to what shows only once the mouse is over what is around it,
// also if the mouse comes there with that press.
func TestPressOnHovered(t *testing.T) {
	p := loadHTML(t, `<!doctype html><title>t</title><style>body { margin: 0 } li { height: 40px } input { visibility: hidden; margin: 0; width: 20px; height: 20px } li:hover input { visibility: visible }</style>
<li id=l><input type=checkbox id=c></li><script>const s = []; for (const k of ["mousedown", "mouseup", "click"]) addEventListener(k, (e) => { s.push(k + " " + e.target.id); document.title = s + " " + c.checked; })</script>`)
	x, y, w, h, _ := p.boxIndex().NodeRect(p.Doc.First("input"))
	p.Press(x+w/2, y+h/2, nil)
	p.Release(x+w/2, y+h/2, nil)
	if got, want := p.Doc.First("title").TextContent(), "mousedown c,mouseup c,click c true"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}
