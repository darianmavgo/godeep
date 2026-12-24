package content

import (
	"strings"
	"testing"
)

// What scripts do with tables, attributes, lists, ranges and shadow trees; the
// answers are Chrome's.
func TestTreeForScripts(t *testing.T) {
	p := framed(t, map[string]string{"/": `<!doctype html><body>
<table id=t><tfoot><tr id=f><td>f</table>
<foo id="-2"></foo><foo id="0"></foo><p id=p class=c>one<b>two</b>three</p>
<input id=i list=l><datalist id=l></datalist><div id=h></div>`}, nil)
	for _, c := range [][2]string{
		{`(() => { const t = document.getElementById("t"), rows = t.rows;
			const a = t.insertRow(); a.id = "a"; a.insertCell().textContent = "x"; a.insertCell(0).id = "first";
			t.createTHead().insertRow().id = "h"; t.createTBody().insertRow().id = "b"; t.createCaption();
			return [...rows].map((r) => r.id + r.rowIndex + r.sectionRowIndex) + " " + a.cells.length + a.cells.first.cellIndex + " " + t.tBodies.length + [...t.children].map((c) => c.localName); })()`,
			"h00,b10,f20,a31 20 1caption,thead,tfoot,tbody"},
		{`(() => { const t = document.getElementById("t"); t.deleteRow(0); t.deleteTFoot(); try { t.deleteRow(5) } catch (e) { return t.rows.length + e.name } })()`, "1IndexSizeError"},
		{`(() => { const e = document.getElementById("p"), a = e.getAttributeNode("class"), all = e.attributes;
			const out = [a === all.class, a === e.getAttributeNode("CLASS"), a instanceof Node, a.ownerElement === e, Object.getOwnPropertyNames(all), all.length];
			e.className = "d"; out.push(a.value); e.removeAttribute("class"); out.push(a.ownerElement, a.value, all.length);
			a.value = "e"; out.push(e.setAttributeNode(a), e.className);
			try { document.body.setAttributeNode(a) } catch (x) { out.push(x.name) }
			try { e.appendChild(a) } catch (x) { out.push(x.name) }
			return out.join(" "); })()`,
			"true true true true 0,1,id,class 2 d  d 1  e InUseAttributeError HierarchyRequestError"},
		{`(() => { "use strict"; const l = document.getElementsByTagName("foo"), out = [l[-2] === l[0], l[0].id, l.namedItem(0) === l[1], l[5], l.item(5), l.nothing, l.toString === Object.prototype.toString];
			try { l[0] = 1 } catch (x) { out.push(x.name) } try { delete l[0] } catch (x) { out.push(x.name) } return out.join(" "); })()`,
			"true -2 true    true TypeError TypeError"},
		{`(() => { const e = document.getElementById("p"), one = e.firstChild, r = document.createRange(), out = [], say = () => out.push((r.startContainer.data || r.startContainer.localName) + r.startOffset + "-" + (r.endContainer.data || r.endContainer.localName) + r.endOffset);
			r.setStart(one, 2); r.setEnd(e, 3); say();
			one.insertData(0, "xx"); say();
			one.deleteData(1, 2); say();
			e.insertBefore(document.createElement("i"), one); say();
			e.querySelector("b").remove(); say();
			const t = one.splitText(1); say();
			e.normalize(); say();
			one.data = "new"; say();
			e.textContent = ""; say();
			return out.join(" "); })()`,
			"one2-p3 xxone4-p3 xne2-p3 xne2-p4 xne2-p3 ne1-p4 xnethree2-p2 new0-p2 p0-p0"},
		{`(() => { const p = document.getElementById("p"), t = [1, 2, 3].map((x) => new Text(x)); p.replaceChildren(...t); return t[1].wholeText })()`, "123"},
		{`(() => { const p = document.getElementById("p"), k = ["a", "b", "c"].map((x) => document.createElement(x)); p.replaceChildren(...k);
			const r = document.createRange(); r.setStart(p, 1); r.setEnd(p, 2);
			p.appendChild(k[0]); const one = r.startOffset + "" + r.endOffset;
			p.insertBefore(k[0], k[1]); const two = r.startOffset + "" + r.endOffset;
			p.replaceChild(document.createElement("q"), k[0]); return one + " " + two + " " + r.startOffset + r.endOffset })()`, "01 02 02"},
		{`document.getElementById("i").list === document.getElementById("l")`, "true"},
		{`(() => { const h = document.getElementById("h"), s = h.attachShadow({ mode: "open", clonable: true }); s.innerHTML = "<u>in</u>"; const c = h.cloneNode();
			let e; try { s.cloneNode() } catch (x) { e = x.name } return [c.shadowRoot.innerHTML, c.shadowRoot.clonable, c.shadowRoot.host === c, e].join(" ") })()`, "<u>in</u> true true NotSupportedError"},
		{`(() => { try { document.createElement("p").insertAdjacentHTML("afterend", "x") } catch (e) { return e.name } })()`, "NoModificationAllowedError"},
		{`(() => { try { document.querySelectorAll() } catch (e) { return e.name } })()`, "TypeError"},
	} {
		if got := eval(t, p, "String("+c[0]+")"); strings.TrimSpace(got) != c[1] {
			t.Errorf("%s\n is %q, want %q", c[0], got, c[1])
		}
	}
}
