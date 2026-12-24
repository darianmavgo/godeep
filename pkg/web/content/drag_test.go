package content

import (
	"strings"
	"testing"
)

const dragHTML = `<!doctype html><body style="margin:0;user-select:none"><div id=bar style="border:7px solid;width:200px;height:50px">x</div><div id=low style="border:3px solid;width:300px;height:200px">y</div><script>
log = [];
for (const n of ["pointermove", "mousemove", "pointerdown", "pointerup", "click", "mouseover", "pointerover", "mouseout", "pointerout", "gotpointercapture", "lostpointercapture"]) document.addEventListener(n, (e) => log.push([n, e.target.id || e.target.nodeName, e.button, e.buttons, e.offsetX, e.offsetY].join(" ")), true);
bar.onpointerdown = (e) => { bar.setPointerCapture(e.pointerId); log.push("has " + bar.hasPointerCapture(1)); };
</script>`

// While an element has captured the pointer, everything goes to it wherever
// the pointer is, with places counted from it, as Chrome has it.
func TestPointerCapture(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://a.example/", dragHTML, Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	check := func(what, want string) {
		t.Helper()
		got, err := p.EvalV8(t.Context(), `log.splice(0).join("\n")`)
		if err != nil || got != strings.TrimSpace(want) {
			t.Errorf("%s: %v\n%s\nwant\n%s", what, err, got, strings.TrimSpace(want))
		}
	}
	p.MouseMove(20, 30)
	p.Press(20, 30, nil)
	check("down", `
pointerover bar -1 0 13 23
mouseover bar 0 0 13 23
pointermove bar -1 0 13 23
mousemove bar 0 0 13 23
pointerdown bar 0 1 13 23
has true`)
	p.MouseMove(50, 200)
	p.MouseMove(60, 350)
	check("moved off it", `
gotpointercapture bar -1 1 43 193
pointermove bar -1 1 43 193
mousemove bar 0 1 43 193
pointermove bar -1 1 53 343
mousemove bar 0 1 53 343`)
	p.Release(60, 200, nil)
	check("up", `
pointermove bar -1 1 53 193
mousemove bar 0 1 53 193
pointerup bar 0 0 53 193
lostpointercapture bar 0 0 53 193
click bar 0 0 53 193
pointerout bar 0 0 53 193
pointerover low 0 0 57 133
mouseout bar 0 0 53 193
mouseover low 0 0 57 133`)
	p.MouseMove(61, 200)
	check("after it", `
pointermove low -1 0 58 133
mousemove low 0 0 58 133`)
}
