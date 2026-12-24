package content

import "testing"

const resetForm = `<!doctype html><form id=f><input id=t value=one><input id=c type=checkbox checked><input id=r1 type=radio name=r checked><input id=r2 type=radio name=r><select id=s><option>a<option selected>b<option>c</select><textarea id=a>text</textarea><input id=h type=hidden value=x><input id=n type=range value=30><button id=b type=reset>Reset</button></form>`

// The expected values are Chromium's.
var resetCases = [][2]string{
	{`globalThis.all = () => [t.value, c.checked, r1.checked, r2.checked, s.value, a.value, h.value, n.value].join(); globalThis.marks = () => [t.getAttribute("value"), c.hasAttribute("checked"), r2.hasAttribute("checked"), s.options[2].hasAttribute("selected"), a.defaultValue, h.getAttribute("value"), n.defaultValue].join(); all()`, "one,true,true,false,b,text,x,30"},
	{`t.value = "two"; c.checked = false; r2.checked = true; s.value = "c"; a.value = "new"; h.value = "y"; n.value = 70; all()`, "two,false,false,true,c,new,y,70"},
	{`marks()`, "one,true,false,false,text,y,30"},
	{`t.outerHTML + c.outerHTML`, `<input id="t" value="one"><input id="c" type="checkbox" checked="">`},
	{`t.cloneNode().value + t.cloneNode().defaultValue + t.attributes.value.value`, "twooneone"},
	{`t.setAttribute("value", "three"); c.removeAttribute("checked"); a.defaultValue = "more"; t.value + t.defaultValue + c.defaultChecked + a.value`, "twothreefalsenew"},
	{`f.onreset = () => false; f.reset(); all()`, "two,false,false,true,c,new,y,70"},
	{`f.onreset = null; f.reset(); all()`, "three,false,true,false,b,more,y,30"},
	{`t.setAttribute("value", "four"); c.setAttribute("checked", ""); t.value + c.checked`, "fourtrue"},
	{`t.value = "x"; b.click(); t.value`, "four"},
	{`t.value = "x"; t.type = "hidden"; t.value`, "x"},
}

func TestFormReset(t *testing.T) { evals(t, loadHTML(t, resetForm), resetCases) }

// A click on the words beside a check box changes it and gives it the focus.
func TestLabelFocusesBox(t *testing.T) {
	p := loadHTML(t, `<!doctype html><label id=l><input id=c type=checkbox> words beside it</label><script>1</script>`)
	b := layoutBoxOf(t, p, "l")
	res := p.Click(b[0]+b[2]-5, b[1]+b[3]/2, nil)
	if res.Focus != p.Doc.ByID("c") {
		t.Errorf("focus on %v", res.Focus)
	}
	evals(t, p, [][2]string{{`c.checked + document.activeElement.id`, "truec"}})
}

// A person's click on the button takes back what the person typed.
func TestResetByPerson(t *testing.T) {
	p := loadHTML(t, resetForm)
	n := p.Doc.ByID("t")
	p.setField(n, "typed")
	evals(t, p, [][2]string{{`t.value + t.defaultValue`, "typedone"}})
	b := layoutBoxOf(t, p, "b")
	p.Click(b[0]+b[2]/2, b[1]+b[3]/2, nil)
	evals(t, p, [][2]string{{`t.value`, "one"}})
}
