package content

import (
	"strings"
	"testing"

	"github.com/darianmavgo/gomium/web/dom"
)

// What a page hears of the right and the middle button. The lines are Chromium
// 162's, for the same page and steps.
func TestOtherButtonsAsChromium(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html><style>body{margin:0}div,a,button{display:block;height:40px;width:200px}</style>
		<div id=n>plain text</div><a id=a href="/next">link</a><button id=b>button</button><div id=p>prevents</div><input id=i value=text><div id=tail tabindex=0>tab</div><a id=q href="/own">own way</a>
		<script>
			const L = [];
			for (const t of ["pointerdown", "mousedown", "pointerup", "mouseup", "click", "auxclick", "contextmenu", "focus", "blur"]) addEventListener(t, (e) => L.push(t + " " + e.target.id + (e instanceof MouseEvent ? " " + e.constructor.name + " " + [e.isTrusted, e.cancelable, e.composed, e.button, e.buttons, e.which, e.detail, e.pointerId, e.pointerType, e.isPrimary, !!e.sourceCapabilities].join() : "")), true);
			p.onpointerdown = (e) => e.preventDefault();
			q.onauxclick = (e) => e.preventDefault();
		</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetViewport(800, 600)
	p.LayoutBox(800, nil)
	var focus *dom.Node
	took := func(r ClickResult) string {
		if r.Focus != nil || r.Blur {
			focus = r.Focus
		}
		return r.Navigate
	}
	const (
		right = "pointerdown # PointerEvent true,true,true,2,2,3,0,1,mouse,true,false|mousedown # MouseEvent true,true,true,2,2,3,1,,,,true|FOCUS" +
			"pointerup # PointerEvent true,true,true,2,0,3,0,1,mouse,true,false|mouseup # MouseEvent true,true,true,2,0,3,1,,,,true|" +
			"auxclick # PointerEvent true,true,true,2,0,3,1,1,mouse,false,true|contextmenu # PointerEvent true,true,true,2,0,3,0,1,mouse,false,true"
		middle = "pointerdown # PointerEvent true,true,true,1,4,2,0,1,mouse,true,false|mousedown # MouseEvent true,true,true,1,4,2,1,,,,true|FOCUS" +
			"pointerup # PointerEvent true,true,true,1,0,2,0,1,mouse,true,false|mouseup # MouseEvent true,true,true,1,0,2,1,,,,true|" +
			"auxclick # PointerEvent true,true,true,1,0,2,1,1,mouse,false,true"
	)
	for _, c := range []struct {
		button        int
		id, focus, to string
	}{
		{RightButton, "n", "", ""},
		{RightButton, "a", "focus a|", ""},
		{RightButton, "b", "blur a|focus b|", ""},
		{RightButton, "p", "", ""},
		{RightButton, "i", "blur b|focus i|", ""},
		{RightButton, "tail", "blur i|focus tail|", ""},
		{MiddleButton, "n", "blur tail|", ""},
		{MiddleButton, "a", "focus a|", "https://example.test/next"},
		{MiddleButton, "b", "blur a|focus b|", ""},
		{MiddleButton, "p", "", ""},
		{MiddleButton, "i", "blur b|focus i|", ""},
		{MiddleButton, "q", "blur i|focus q|", ""},
	} {
		x, y, w, h, _ := p.Rect(p.Doc.ByID(c.id))
		x, y = x+min(12, w/2)+p.scrollX, y+h/2+p.scrollY
		took(p.PressOther(x, y, c.button, focus))
		to := took(p.ReleaseOther(x, y, c.button, focus))
		want := map[int]string{RightButton: right, MiddleButton: middle}[c.button]
		want = strings.ReplaceAll(strings.Replace(want, "FOCUS", c.focus, 1), "#", c.id)
		if c.id == "p" { // no mouse events after a pointerdown that was prevented
			var kept []string
			for _, l := range strings.Split(want, "|") {
				if !strings.HasPrefix(l, "mouse") {
					kept = append(kept, l)
				}
			}
			want = strings.Join(kept, "|")
		}
		if got, _ := p.EvalV8(t.Context(), `L.splice(0).join("|")`); got != want || to != c.to {
			t.Errorf("button %d on %s: to %q\n%s, not\n%s", c.button, c.id, to, got, want)
		}
	}
}
