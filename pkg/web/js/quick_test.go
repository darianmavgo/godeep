package js

import (
	"testing"

	"godeep/pkg/web/v8/value"
)

// TestQuick reads nodes of all kinds in the quick way and, with that taken off, in the
// prelude's own, which must give the same.
func TestQuick(t *testing.T) {
	r := newStyleRuntime(t)
	const ask = `
		const all = globalThis.all ??= (() => {
			document.body.innerHTML = '<div id=a class="x y" Data-K=v>x<!--c--><b hidden></b>y<svg viewBox="0 0 1 1" id=s xlink:href="#q"><g/></svg><template id=t><i></i></template><form id=f><input name=id><input name=parentNode checked value=7></form></div><p></p>';
			const a = document.getElementById("a"), l = [document, document.doctype, document.implementation.createHTMLDocument("t"), document.createDocumentFragment(), a.attachShadow({ mode: "open" })];
			l[4].append(document.createElement("slot"), "in");
			const x = new DOMParser().parseFromString("<r A='1'><!--c--><?p d?><![CDATA[z]]><q:k xmlns:q='u' q:a='2'/></r>", "text/xml");
			const alone = document.createElement("em"), ns = document.createElementNS("u", "p:Q");
			alone.setAttributeNode(document.createAttribute("k"));
			for (const root of [document, x, l[4], document.getElementById("t").content, l[2]]) for (const go = (n) => { l.push(n); n.childNodes.forEach(go); }, i = [0]; i.length; i.pop()) go(root);
			return [...l.filter(Boolean), alone, ns, document.createTextNode("t"), document.createAttribute("z")];
		})();
		const at = (v) => (v !== null && typeof v === "object" ? all.indexOf(v) + "/" + v.nodeName : typeof v + v), out = [];
		const tell = (f) => { try { out.push(at(f())); } catch (e) { out.push(e.name + e.message); } };
		const odd = [{}, null, 1, Object.create(all[0]), Node.prototype, Element.prototype, window];
		for (const [C, names] of [[Node, "parentNode parentElement firstChild lastChild nextSibling previousSibling isConnected nodeType ownerDocument"],
			[Element, "firstElementChild lastElementChild nextElementSibling previousElementSibling id className"], [CharacterData, "data nextElementSibling previousElementSibling"]])
			for (const k of names.split(" ")) {
				const get = Object.getOwnPropertyDescriptor(C.prototype, k).get;
				for (const n of all) if (n instanceof C) tell(() => n[k]);
				for (const o of [...all, ...odd]) tell(() => get.call(o));
			}
		for (const n of all) {
			tell(() => n.hasChildNodes()); tell(() => n.contains()); tell(() => n.contains(null)); tell(() => n.contains(undefined)); tell(() => n.contains({}));
			for (const m of all) tell(() => n.contains(m));
			if (n instanceof Element) for (const k of ["id", "ID", "class", "data-k", "viewbox", "viewBox", "xlink:href", "A", "a", "q:a", "checked", "value", "hidden", "k", "", null, 7]) { tell(() => n.getAttribute(k)); tell(() => n.hasAttribute(k)); }
		}
		return out;`
	var quick, slow []string
	evalJSON(t, r, ask, &quick)
	off := 0
	for _, class := range []string{"Node", "Element", "CharacterData"} {
		p := r.protoOf(class)
		for _, k := range p.OwnKeys(false) {
			v, a := p.Peek(k)
			if a != nil {
				v = a.Get
			}
			if v.Kind() == value.KindFunction && v.Fn().Quick != nil {
				v.Fn().Quick = nil
				off++
			}
		}
	}
	evalJSON(t, r, ask, &slow)
	if off < 20 || len(quick) < 1000 || len(quick) != len(slow) {
		t.Fatalf("%d quick ones, %d and %d answers", off, len(quick), len(slow))
	}
	for i := range quick {
		if quick[i] != slow[i] {
			t.Errorf("answer %d: quick %s, slow %s", i, quick[i], slow[i])
		}
	}
}
