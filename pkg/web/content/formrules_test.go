package content

import "testing"

// What fields hold and tell scripts, as in Chromium 162.
func TestFieldRules(t *testing.T) {
	p := loadHTML(t, `<!doctype html><textarea id=a>one</textarea><input id=i><input id=m type=email multiple><label id=l for=i>x</label><div id=d></div><script>
let changes = 0; i.onchange = () => changes++;
const type = (s) => document.execCommand("insertText", false, s);</script>`)
	evalAll(t, p, [][2]string{
		{`a.value = "two"; [a.value, a.textContent, a.defaultValue].join()`, "two,one,one"},
		{`a.textContent = "three"; a.value + a.form`, "twonull"},
		{`const n = document.createElement("textarea"); n.append("a\r\nb", document.createElement("b")); n.lastChild.textContent = "no"; JSON.stringify(n.value)`, `"a\nb"`},
		{`i.focus(); type("abc"); i.value = "xyz"; i.blur(); changes + ""`, "1"},
		{`i.focus(); type("q"); document.execCommand("delete"); i.blur(); changes + ""`, "1"},
		{`l.focus(); document.activeElement.id`, "i"},
		{`i.value = "seen"; i.select(); getSelection().toString()`, "seen"},
		{`i.maxLength = 3; i.value = ""; type("ab\u{10000}"); i.value`, "ab"},
		{`m.value = "a@b.c,\u3000d@e.f"; m.validity.typeMismatch + ""`, "true"},
		{`d.innerHTML = "<input type=file required>"; d.firstChild.validity.valueMissing + ""`, "true"},
		{`const o = document.createElement("div"); o.innerHTML = "<input type=radio name=r checked><input type=radio name=r checked>"; const was = o.firstChild.checked; document.body.append(o); [was, o.firstChild.checked, o.lastChild.checked].join()`, "true,false,true"},
	})
}
