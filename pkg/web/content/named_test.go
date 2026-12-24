package content

import (
	"strings"
	"testing"
)

// A handler in an attribute sees its element's properties, those of its form
// and those of the document before the global variables, and a form and a select
// have their elements as properties. The answers are Chromium 162's.
func TestFormsAndHandlers(t *testing.T) {
	p := framed(t, map[string]string{"/": `<body onload="nosuch(1)"><script>
	const out = [], say = (...l) => out.push(l.join(" "));
	var value = "global", other = "g";
	addEventListener("error", (e) => say(e.message, e.filename.replace(/.*\//, "") + ":" + e.lineno + ":" + e.colno, e.error.stack.split("\n")[1].trim().split(" ")[1].replace(/.*\//, "")));
</script>
<form id=f action=/orig><input id=i name=iname value=v onclick="say(value, name, other, elements.length, URL.length > 9, this === event.target); value = 'set';
  nope()"><input name=action><input name=r type=radio value=1><input name=r type=radio value=2 checked><img name=pic onclick="say(typeof elements)"></form>
<label for=out><input form=f id=out><b id=b onclick="}); say('escaped'); (function() {"></b></label><svg id=s onclick="say(typeof evt, typeof event)"></svg>
<select id=sel><option>a<option>b</select>
<script>
	const $ = (id) => document.getElementById(id), f = $("f");
	for (const id of ["i", "b", "s"]) $(id).dispatchEvent(new MouseEvent("click", { bubbles: true }));
	f.pic.onclick();
	say($("i").value, value, $("i").onclick.name, $("i").onclick.toString().split("\n")[0], $("s").onclick.toString().split("\n")[0]);
	say(f.iname === $("i"), f[0] === $("i"), f.length, f.out === $("out"), $("out").form === f, $("out").labels.length, f.action.name, f.getAttribute("action"), f.r.value, f.r === f.r, "none" in f);
	say(Object.keys(f), Object.hasOwn(f, "iname"), [...f].length);
	f.iname = 5; f.action = "/new"; say(f.iname.id, f.getAttribute("action"));
	(() => { "use strict"; for (const go of [() => { f.iname = 5; }, () => { f[0] = 5; }, () => delete f[0], () => Object.defineProperty(f, "iname", { value: 1 })]) try { say(go()); } catch (e) { say(e.message); } })();
	f.iname.name = "later"; say(f.iname === $("i"), f.later === $("i")); $("i").remove(); say(f.iname, f.later);
	const s = $("sel"), o = s.options;
	o[2] = new Option("c", "3"); say(s.length, o.length, s[2].value, o === s.options, Object.keys(s)); s[0] = null; say(o.length, o[0].value);
	o.add(new Option("d", "4"), 0); say(o[0].value); o.remove(0); o.length = 1; say(o.length, s.value); o.length = 0; say(s.length); s.length = 2; say(o.length);
</script>`}, nil)
	want := `v iname g 5 true true
Uncaught ReferenceError: nope is not defined :8:3 HTMLInputElement.onclick
Uncaught SyntaxError: Unexpected token '}' :8:89 :12:42
object object
object
set global onclick function onclick(event) { function onclick(evt) {
true true 5 true true 1 action /orig 2 true false
0,1,2,3,4 true 5
i /new
Failed to set a named property 'iname' on 'HTMLFormElement': Named property setter is not supported.
Failed to set an indexed property [0] on 'HTMLFormElement': Indexed property setter is not supported.
Failed to delete an indexed property [0] from 'HTMLFormElement': Index property deleter is not supported.
Failed to set a named property 'iname' on 'HTMLFormElement': Named property setter is not supported.
true true
 
3 3 3 true 0,1,2
2 b
4
1 b
0
2
Uncaught ReferenceError: nosuch is not defined :1:41 onload`
	got, err := p.EvalV8(t.Context(), `out.join("\n")`)
	if err != nil {
		t.Fatal(err)
	}
	for i, w := range strings.Split(want, "\n") {
		if l := strings.Split(got, "\n"); i >= len(l) || l[i] != w {
			t.Errorf("line %d: want %q, all:\n%s", i, w, got)
			break
		}
	}
}
