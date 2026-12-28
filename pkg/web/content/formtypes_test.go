package content

import (
	"testing"

	"github.com/darianmavgo/gomium/web/dom"
)

func keys(p *Page, n *dom.Node, l ...string) *dom.Node {
	for _, k := range l {
		ev := KeyInputEvent{Key: k}
		if len(k) == 1 || k[0] >= '0' && k[0] <= '9' {
			ev = KeyInputEvent{Text: k}
		}
		var res ClickResult
		if p.Typing(n) || p.TakesArrows(n) {
			res = p.KeyInput(n, ev)
		} else {
			res = p.KeyDown(n, ev)
			p.KeyUp(n, ev)
		}
		if res.Focus != nil {
			n = res.Focus
		}
	}
	return n
}

func letters(s string) (l []string) {
	for _, r := range s {
		l = append(l, string(r))
	}
	return l
}

// Dates and times are typed part by part.
func TestDateKeys(t *testing.T) {
	p := loadHTML(t, `<!doctype html><form id=f action="/sent"><input id=d type=date name=d><input id=t type=time name=t><input id=w type=week name=w><input id=m type=month name=m><button id=go>Go</button></form>
<script>window.log = []; for (const k of ["input", "change"]) f.addEventListener(k, (e) => log.push(e.type + "-" + e.target.id + "=" + e.target.value))</script>`)
	d := p.Doc.ByID("d")
	n := keys(p, nil, "Tab")
	if n != d {
		t.Fatalf("Tab goes to %v", n)
	}
	n = keys(p, n, letters("2026")...)
	n = keys(p, n, "ArrowRight", "1", "2", "2", "4")
	evals(t, p, [][2]string{{"d.value + ' ' + d.valueAsNumber + ' ' + d.valueAsDate.toISOString()", "2026-12-24 1798070400000 2026-12-24T00:00:00.000Z"}, {"log.join()", "input-d=2026-12-02,change-d=2026-12-02,input-d=2026-12-24,change-d=2026-12-24"}})
	keys(p, n, "Backspace")
	evals(t, p, [][2]string{{"d.value + d.validity.badInput", "true"}})
	keys(p, n, "3", "1", "ArrowUp")
	evals(t, p, [][2]string{{"d.value + d.validity.badInput", "2026-12-01false"}})
	n = keys(p, n, "Tab")
	if n != p.Doc.ByID("t") {
		t.Fatalf("Tab goes to %v after the last part", n)
	}
	n = keys(p, n, "0", "2", "3", "0", "p", "m", "Tab", "5", "2", "2", "0", "2", "6", "Tab", "D", "e", "Tab", "2", "0", "2", "6")
	evals(t, p, [][2]string{{"[t.value, w.value, m.value, t.valueAsNumber, m.valueAsNumber, w.valueAsDate.toISOString().slice(0, 10)].join()", "14:30,2026-W52,2026-12,52200000,683,2026-12-21"},
		{"d.valueAsDate = new Date(0); t.valueAsNumber = 61000; w.valueAsNumber = 0; m.valueAsNumber = 1; [d.value, t.value, w.value, m.value].join()", "1970-01-01,00:01:01,1970-W01,1970-02"}})
}

// Numbers: only what can be one is typed, and the arrows step.
func TestNumberKeys(t *testing.T) {
	p := loadHTML(t, `<!doctype html><input id=a type=number min=1 max=6 step=2.5><input id=b type=number value=abc><input id=c type=range><input id=d type=color value=red><input id=e type=email value=" a@b.c ">`)
	evals(t, p, [][2]string{{"[b.value, b.validity.badInput, c.value, d.value, e.value].join()", ",false,50,#ff0000,a@b.c"}})
	a := keys(p, p.Doc.ByID("a"), "1", "x", "2")
	evals(t, p, [][2]string{{"a.value", "12"}})
	keys(p, a, "Backspace", "ArrowUp")
	evals(t, p, [][2]string{{"a.value", "3.5"}})
	keys(p, a, "ArrowUp", "ArrowUp")
	evals(t, p, [][2]string{{"a.value", "6"}})
	keys(p, a, "Backspace", "-", "e")
	evals(t, p, [][2]string{{"a.value + a.validity.badInput", "true"}})
}

func TestRadioKeys(t *testing.T) {
	p := loadHTML(t, `<!doctype html><form id=f><input type=radio name=r id=a><input type=radio name=r id=b checked><input type=radio name=r id=c disabled><input type=radio name=r id=d><input id=x></form><script>1</script>`)
	n := keys(p, nil, "Tab")
	if n != p.Doc.ByID("b") {
		t.Fatalf("Tab goes to %v", n)
	}
	n = keys(p, n, "ArrowDown")
	evals(t, p, [][2]string{{"[a.checked, b.checked, d.checked].join() + document.activeElement.id", "false,false,trued"}})
	n = keys(p, n, "ArrowRight")
	evals(t, p, [][2]string{{"[a.checked, b.checked, d.checked].join()", "true,false,false"}})
	if n = keys(p, n, "Tab"); n != p.Doc.ByID("x") {
		t.Errorf("Tab goes to %v after the group", n)
	}
}

func TestListWithCtrl(t *testing.T) {
	p := loadHTML(t, `<!doctype html><form><select id=s multiple><option id=a>a<option id=b>b<option id=c>c<option id=d>d</select></form>`)
	at := func(id string, h Held) {
		p.Held = h
		clickOn(t, p, id, nil)
		p.Held = Held{}
	}
	is := func(want string) {
		t.Helper()
		evals(t, p, [][2]string{{"[...s.selectedOptions].map((o) => o.value).join('')", want}})
	}
	at("a", Held{})
	at("c", Held{Ctrl: true})
	is("ac")
	at("a", Held{Ctrl: true})
	is("c")
	at("d", Held{Shift: true})
	is("cd")
	at("b", Held{})
	is("b")
}

func TestPictureButton(t *testing.T) {
	p := loadHTML(t, `<!doctype html><form action="/sent"><input name=a value=1><input type=image id=i name=i style="width:100px;height:40px"></form>`)
	if res := clickOn(t, p, "i", nil); res.Navigate != "https://fields.test/sent?a=1&i.x=50&i.y=20" {
		t.Errorf("sent to %q", res.Navigate)
	}
}
