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

// A selectedcontent shows a copy of the chosen option, as in Chromium 162: at once
// after a choice or an insertion, by a microtask after a removal.
func TestSelectedContent(t *testing.T) {
	p := loadHTML(t, `<!doctype html><form id=f><select id=s><button><selectedcontent id=c>x</selectedcontent></button><option><b>one</b><option>two<script>window.runs = (window.runs || 0) + 1</script><option id=three disabled>three</select></form>
<a href="#there"><button id=b>b</button></a><select id=r><button><selectedcontent id=q></selectedcontent></button><option>one<option>two</select>
<script>const at = [c.innerHTML]; r.options[0].remove(); at.push(q.innerHTML);</script>`)
	evalAll(t, p, [][2]string{
		{`at[0]`, "<b>one</b>"},
		{`s.selectedIndex = 1; c.innerHTML + runs`, "two1"},
		{`at[1] + q.innerHTML`, "onetwo"},
		{`s.add(new Option("four", "4", true, true)); c.innerHTML`, "four"},
		{`f.reset(); c.innerHTML + s.selectedOptions.length`, "four1"},
		{`s.value = "one"; c.innerHTML`, "<b>one</b>"},
		{`three.disabled = false; three.setAttribute("selected", ""); c.innerHTML`, "three"},
		{`s.selectedIndex = -1; c.innerHTML`, ""},
		{`b.click(); location.hash`, "#there"},
	})
}

// Small rules of fields and what is around them, as in Chromium 162.
func TestFieldTrifles(t *testing.T) {
	p := loadHTML(t, `<!doctype html><fieldset id=g><input id=i></fieldset><form id=f><textarea name=c dir=auto dirname=d></textarea></form><progress id=m max=42></progress>
<label><button id=b type=button></button><label id=l>x</label></label><div id=o popover>a<b id=in>b</b></div><button id=opener popovertarget=o>c</button>`)
	evalAll(t, p, [][2]string{
		{`i.focus(); document.execCommand("insertText", false, "a"); g.disabled = true; document.execCommand("insertText", false, "b"); i.value`, "a"},
		{`f.c.value = "\u0645"; new URLSearchParams(new FormData(f)).get("d")`, "rtl"},
		{`m.max = 0; m.max = -3; m.max + ""`, "42"},
		{`let n = 0; b.onclick = () => n++; l.click(); n + ""`, "0"},
		{`const d = document.createElement("div"); d.innerHTML = "<input list=x><datalist id=x>"; d.firstChild.list.id`, "x"},
		{`opener.append(o); opener.click(); document.getElementById("in").click(); o.matches(":popover-open") + ""`, "true"},
	})
}

// How wide number fields are, and buttons with a picture, as in Chromium 162.
func TestFieldSizes(t *testing.T) {
	p := loadHTML(t, `<!doctype html><style>#bare::-webkit-inner-spin-button { display: none }</style>
<input id=text><input id=n type=number size=3><input id=bare type=number min=-10 max=5 step=0.25><input id=own type=number min=-10 max=5 step=0.25>
<input id=five size=6><input id=pic type=image width=10 height=20><input id=alt type=image alt="a long text"><input id=none type=image width=30 style="display:none">
<iframe id=fr></iframe><script>fr.contentDocument.write("<!doctype html><textarea style='width:50px;padding:8px;border:1px solid'></textarea>"); fr.contentDocument.close();</script>`)
	evalAll(t, p, [][2]string{
		{`n.offsetWidth === text.offsetWidth ? "same" : n.offsetWidth + " " + text.offsetWidth`, "same"},
		{`own.offsetWidth - bare.offsetWidth + ""`, "15"},
		{`bare.offsetWidth - five.offsetWidth + ""`, "0"}, // -10.25
		{`[pic.width, pic.height, none.width, none.height, text.width].join()`, "10,20,30,0,0"},
		{`alt.offsetWidth > 40 ? "text" : alt.offsetWidth + ""`, "text"},
		{`fr.contentDocument.querySelector("textarea").offsetWidth + ""`, "68"},
	})
}
