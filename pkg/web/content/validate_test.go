package content

import (
	"testing"

	"github.com/darianmavgo/gomium/web/dom"
)

const signUp = `<!doctype html><style>input:invalid{color:red}input:user-invalid{background:rgb(1, 2, 3)}</style>
<form id=f action="/sent"><input id=a name=a required minlength=3><input id=b name=b type=email value=x><button id=go>Go</button></form>`

func clickOn(t *testing.T, p *Page, id string, focus *dom.Node) ClickResult {
	t.Helper()
	b := layoutBoxOf(t, p, id)
	return p.Click(b[0]+b[2]/2, b[1]+b[3]/2, focus)
}

func layoutBoxOf(t *testing.T, p *Page, id string) [4]float64 {
	t.Helper()
	p.LayoutBox(800, nil)
	x, y, w, h, ok := p.Rect(p.Doc.ByID(id))
	if !ok {
		t.Fatalf("%s has no box", id)
	}
	return [4]float64{x, y, w, h}
}

// A form with a wrong field isn't sent, with scripts on the page or without.
func TestFormRefused(t *testing.T) {
	for _, script := range []string{"", `<script>window.log = []; f.addEventListener("submit", () => log.push("submit"));
for (const e of [a, b]) for (const k of ["invalid", "change"]) e.addEventListener(k, (ev) => log.push(ev.type + e.id));</script>`} {
		p := loadHTML(t, signUp+script)
		a, b := p.Doc.ByID("a"), p.Doc.ByID("b")
		res := clickOn(t, p, "go", nil)
		if res.Navigate != "" || res.Focus != a || p.bubble == nil || p.bubble.at != a {
			t.Fatalf("sent to %q, focus %v, bubble %v", res.Navigate, res.Focus, p.bubble)
		}
		if p.LayoutBox(800, a); p.Styles[a].Background.B != 3 {
			t.Error("the field doesn't match :user-invalid")
		}
		p.KeyInput(a, KeyInputEvent{Text: "ab"})
		if p.bubble != nil {
			t.Error("the message stays while the person types")
		}
		if res = clickOn(t, p, "go", a); res.Navigate != "" || p.bubble == nil {
			t.Error("a short text is sent")
		}
		p.KeyInput(a, KeyInputEvent{Text: "c"})
		if res = clickOn(t, p, "go", a); res.Navigate != "" || res.Focus != b || p.bubble == nil || p.bubble.at != b {
			t.Error("a wrong address is sent")
		}
		p.KeyInput(b, KeyInputEvent{Text: "a@"})
		if res = clickOn(t, p, "go", b); res.Navigate != "https://fields.test/sent?a=abc&b=a%40x" {
			t.Errorf("sent to %q", res.Navigate)
		}
		if script != "" {
			evals(t, p, [][2]string{{`log.join()`, "invalida,invalidb,changea,invalida,invalidb,changea,invalidb,changeb,submit"}})
		}
	}
}

func TestValidityForScripts(t *testing.T) {
	p := loadHTML(t, signUp+`<form id=g novalidate><input required></form><fieldset id=s><input required id=q></fieldset>`)
	evals(t, p, [][2]string{
		{`[a.checkValidity(), a.validity.valid, a.validity.valueMissing, a.validationMessage, b.validity.typeMismatch, a.willValidate, go.willValidate, f.checkValidity()].join()`, "false,false,true,Please fill out this field.,true,true,true,false"},
		{`a.value = "x"; a.checkValidity() + "" + a.validity.tooShort`, "truefalse"},
		{`a.setCustomValidity("Taken"); a.validationMessage + a.validity.customError + a.checkValidity() + document.querySelectorAll(":invalid").length`, "Takentruefalse7"},
		{`getComputedStyle(a).color`, "rgb(255, 0, 0)"},
		{`a.setCustomValidity(""); b.value = "a@b.c"; f.checkValidity() + "" + f.matches(":valid") + s.matches(":invalid") + getComputedStyle(a).color`, "truetruetruergb(0, 0, 0)"},
		{`q.oninvalid = (e) => e.preventDefault(); q.reportValidity() + "" + (document.activeElement === q)`, "falsefalse"},
		{`q.oninvalid = null; q.reportValidity() + "" + (document.activeElement === q)`, "falsetrue"},
		{`[...document.querySelectorAll("input:read-only")].length`, "0"},
		{`globalThis.sent = 0; g.onsubmit = (e) => { sent++; e.preventDefault() }; g.requestSubmit(); sent`, "1"},
	})
}
