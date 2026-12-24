package content

import "testing"

// A window can be a fraction of a pixel wide. Chromium still gives whole
// numbers for most sizes, and sites send them to servers that take no other
// (YouTube's answers 400). The expected values are Chrome's, by its rules.
func TestSizesAreWhole(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/", `<body style="margin:0">
<div id=d style="width:50.5%;height:33.3px;border:1px solid;overflow:hidden"><div style="height:100.7px;width:900.2px">x</div></div>
<div id=f style="position:absolute;left:10.6px;top:20.5px;width:30.5px;height:40.4px"></div><div style="height:3000.4px"></div>
<script>var seen = []; for (const t of ["mousemove", "pointermove", "click"]) addEventListener(t, (e) => seen.push(t, e.clientX, e.clientY, e.x, e.pageY, e.movementX));</script>`, Options{WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	p.SetViewport(853.6, 555.4)
	p.LayoutBox(853.6, nil)
	p.ScrollTo(0, 10.5)
	is := func(expr, want string) {
		t.Helper()
		if got, err := p.EvalV8(t.Context(), "String("+expr+")"); err != nil || got != want {
			t.Errorf("%s: %v (%v), want %s", expr, got, err, want)
		}
	}
	is(`[innerWidth, innerHeight, outerWidth, outerHeight, screenX, screenY]`, "854,555,854,555,0,0")
	is(`[screen.width, screen.height, screen.availWidth, screen.availHeight, screen.availLeft, screen.availTop]`, "854,555,854,555,0,0")
	is(`["html", "#d", "#f"].map((s) => document.querySelector(s)).flatMap((e) => [e.clientWidth, e.clientHeight, e.offsetWidth, e.offsetHeight, e.offsetLeft, e.offsetTop, e.scrollWidth, e.scrollHeight]).every(Number.isInteger)`, "true")
	is(`[f.offsetLeft, f.offsetTop, f.offsetWidth, f.offsetHeight, f.clientWidth]`, "11,21,31,40,31")
	is(`[visualViewport.width, visualViewport.height, scrollY, f.getBoundingClientRect().width]`, "853.6,555.4,10.5,30.5")
	for _, c := range [][2]string{
		{"new MouseEvent('mousemove', o)", "1,-3,1,3,4,1"},
		{"new MouseEvent('click', o)", "1,-3,1,3,4,1"},
		{"new PointerEvent('pointermove', o)", "1.7,-2.3,1.7,3.6,4.5,1"},
		{"new PointerEvent('click', o)", "1,-3,1,3,4,1"},
	} {
		is(`((o) => { const e = `+c[0]+`; return [e.clientX, e.clientY, e.x, e.screenX, e.screenY, e.movementX]; })({ clientX: 1.7, clientY: -2.3, screenX: 3.6, screenY: 4.5, movementX: 1.5 })`, c[1])
	}
	p.MouseMove(100.2, 200.2)
	is(`(seen.length = 0, 0)`, "0")
	p.MouseMove(101.1, 200.7)
	is(`seen`, "pointermove,101.1,190.2,101.1,200.7,1,mousemove,101,190,101,200,1")
}
