package content

import (
	"testing"

	"github.com/darianmavgo/gomium/web/layout"
)

// Whether the focus shows, as in Chromium 162.
func TestFocusRing(t *testing.T) {
	const page = `<!doctype html><input id=a><button id=b>b</button><a href=#x id=c>x</a><button id=d>d</button>`
	p := loadHTML(t, page+`<script>var on = (id, o) => { document.activeElement.blur(); document.getElementById(id).focus(o); return ring(); }, ring = () => document.activeElement.id + document.activeElement.matches(":focus-visible");</script>`)
	press := func(id string) {
		x, y, w, h, _ := layout.NodeRect(p.LayoutBox(800, nil), p.Doc.ByID(id))
		p.Click(x+w/2, y+h/2, nil)
	}
	evals(t, p, [][2]string{
		{`on("b")`, "btrue"}, {`on("c", {focusVisible: false})`, "cfalse"}, {`on("a", {focusVisible: false})`, "afalse"},
		{`document.activeElement.focus({focusVisible: true}); ring()`, "afalse"},
	})
	press("b")
	evals(t, p, [][2]string{{`ring()`, "bfalse"}, {`on("c")`, "cfalse"}, {`on("a")`, "atrue"}, {`on("d", {focusVisible: true})`, "dtrue"}})
	press("b")
	p.KeyInput(p.Doc.ByID("b"), KeyInputEvent{Key: "Shift", Held: Held{Ctrl: true}})
	evals(t, p, [][2]string{{`ring()`, "bfalse"}})
	p.KeyInput(p.Doc.ByID("b"), KeyInputEvent{Key: "ArrowDown"})
	evals(t, p, [][2]string{{`ring()`, "btrue"}, {`on("d")`, "dtrue"}})
}
