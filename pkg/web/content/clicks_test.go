package content

import (
	"strings"
	"testing"

	"github.com/darianmavgo/gomium/web/dom"
)

// What a page hears of clicks by mouse, by key, through a label and by script.
// The lines are Chromium 162's, for the same page and steps.
func TestClicksAsChromium(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html><style>p{margin:4px}</style>
		<p><button id=b>button</button> <a id=a href="#x">link</a></p>
		<p><label id=lc for=c>label of checkbox</label> <input id=c type=checkbox></p>
		<p><label id=lb for=b>label of button</label></p>
		<p><label id=lw><span id=sp>wrapped</span> <input id=w type=checkbox> <button type=button id=bi>inside</button></label></p>
		<p><label id=ld for=d>label of disabled</label> <input id=d type=checkbox disabled></p>
		<form id=f><input id=ft> <button id=fs><i id=in>send</i></button> <label id=lf for=fs>label of send</label></form>
		<p id=x>x</p>
		<script>
			const L = [];
			f.onsubmit = (e) => { L.push("submit by " + e.submitter.id); return false; };
			for (const t of ["click", "change", "focus", "blur"]) addEventListener(t, (e) => {
				L.push(t + " " + e.target.id + (e instanceof MouseEvent ? [e.isTrusted ? " person" : " script", e.constructor.name, e.detail, e.pointerType + e.pointerId, e.clientX > 0, e.shiftKey, e.isPrimary, !!e.sourceCapabilities].join() : ""));
			}, true);
		</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetViewport(800, 600)
	p.LayoutBox(800, nil)
	var focus *dom.Node
	took := func(r ClickResult) {
		if r.Focus != nil || r.Blur {
			focus = r.Focus
		}
	}
	const mouse, key, script = "person,PointerEvent,1,mouse1,true,false,false,true", "person,PointerEvent,0,-1,false,false,false,false", "script,PointerEvent,0,-1,false,false,false,false"
	for _, c := range []struct{ do, want string }{
		{"click b", "focus b|click b " + mouse},
		{"click lc", "blur b|click lc " + mouse + "|focus c|click c " + mouse + "|change c"},
		{"click lb", "blur c|click lb " + mouse + "|focus b|click b " + mouse},
		{"click sp", "blur b|click sp " + mouse + "|focus w|click w " + mouse + "|change w"},
		{"click bi", "blur w|focus bi|click bi " + mouse},
		{"click ld", "blur bi|click ld " + mouse},
		{"click lf", "click lf " + mouse + "|focus fs|click fs " + mouse + "|submit by fs"},
		{"click a", "blur fs|focus a|click a " + mouse + "|blur a"},
		{"click ft", "focus ft|click ft " + mouse},
		{"enter", "click fs " + key + "|submit by fs"},
		{"c.click()", "click c " + script + "|change c"},
		{"lc.click()", "click lc " + script + "|blur ft|focus c|click c script,PointerEvent,0,-1,false,false,false,true|change c"},
		{"document.getElementById('in').click()", "click in " + script + "|submit by fs"},
		{"fs.dispatchEvent(new MouseEvent('click', {bubbles: true}))", "click fs script,MouseEvent,0,NaN,false,false,,false|submit by fs"},
		{"fs.dispatchEvent(new Event('click', {bubbles: true}))", "click fs"},
		{"a.dispatchEvent(new MouseEvent('click', {bubbles: true, shiftKey: true})); L.push(location.hash)", "click a script,MouseEvent,0,NaN,false,true,,false|#x"},
		{"d.click()", ""},
	} {
		if id, ok := strings.CutPrefix(c.do, "click "); ok {
			x, y, w, h, _ := p.Rect(p.Doc.ByID(id))
			took(p.Click(x+min(12, w/2)+p.scrollX, y+h/2+p.scrollY, focus))
		} else if c.do == "enter" {
			took(p.KeyInput(focus, KeyInputEvent{Key: "Enter", Text: "\n"}))
		} else if _, err := p.EvalV8(t.Context(), c.do); err != nil {
			t.Fatal(c.do, err)
		}
		if got, _ := p.EvalV8(t.Context(), `L.splice(0).join("|")`); got != c.want {
			t.Errorf("%s:\n%v, not\n%s", c.do, got, c.want)
		}
	}

	// A prevented pointerdown keeps the focus where it is, but the click comes.
	_, _ = p.EvalV8(t.Context(), "ft.focus(); L.length = 0; x.onpointerdown = (e) => e.preventDefault()")
	focus = p.Doc.ByID("ft")
	x, y, _, _, _ := p.Rect(p.Doc.ByID("x"))
	took(p.Click(x+3+p.scrollX, y+3+p.scrollY, focus))
	if got, _ := p.EvalV8(t.Context(), "L.splice(0).join('|') + document.activeElement.id"); got != "click x "+mouse+"ft" || focus != p.Doc.ByID("ft") {
		t.Errorf("prevented pointerdown: %s", got)
	}

	x, y, _, _, _ = p.Rect(p.Doc.ByID("b"))
	p.Held = Held{Ctrl: true, Alt: true, Meta: true}
	_, _ = p.EvalV8(t.Context(), `onclick = (e) => L.push([e.ctrlKey, e.altKey, e.metaKey, e.shiftKey, e.which, e.layerX > 0, e.toElement])`)
	p.Click(x+5+p.scrollX, y+5+p.scrollY, nil)
	if got, _ := p.EvalV8(t.Context(), `L.pop() + ""`); got != "true,true,true,false,1,true," {
		t.Errorf("held keys: %v", got)
	}
}
