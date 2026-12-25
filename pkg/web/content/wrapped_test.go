package content

import "testing"

// Libraries read names off the prototypes that no list has there, and put
// their own members in the place of the public ones, which ask the page again.
func TestWrappedMembers(t *testing.T) {
	p := framed(t, map[string]string{"/": `<!doctype html><form><input id=a name=b value=1><input type=radio name=r><input type=radio name=r></form>
		<div id=d title=t></div><script>
		window.errors = [];
		const attempt = (what, fn) => { try { const v = fn(); if (v !== undefined) errors.push(what + ": " + v); } catch (e) { if (!(e instanceof TypeError)) errors.push(what + ": " + e); } };
		// core-js: is there a forEach on each kind of list?
		for (const name of Object.getOwnPropertyNames(window)) {
			let proto;
			try { proto = window[name] && window[name].prototype } catch (e) {}
			if (!proto || typeof proto !== "object") continue;
			for (const k of ["zz", "_n", "constructor", "length", "0"]) attempt(name + "." + k, () => { proto[k]; k in proto; Object.getOwnPropertyDescriptor(proto, k); });
			attempt(name + " keys", () => { Object.keys(proto); });
		}
		HTMLCollection.prototype.forEach = Array.prototype.forEach;
		let n = 0;
		document.forms[0].children.forEach(() => { n++; });
		if (n !== 3) errors.push("forEach: " + n);

		const wrap = (proto, name, fn) => { const d = Object.getOwnPropertyDescriptor(proto, name); Object.defineProperty(proto, name, { ...d, ...fn(d) }); };
		wrap(Element.prototype, "getAttribute", () => ({ value(k) { const a = this.attributes[k]; return a ? a.value : null; } }));
		wrap(Element.prototype, "getAttributeNode", () => ({ value(k) { return this.attributes.getNamedItem(k); } }));
		wrap(Element.prototype, "getAttributeNodeNS", () => ({ value(ns, k) { return this.attributes.getNamedItemNS(ns, k); } }));
		wrap(Element.prototype, "innerHTML", () => ({ get() { return this.getHTML(); }, set(v) { this.setHTMLUnsafe(v); } }));
		wrap(HTMLCollection.prototype, "namedItem", () => ({ value(k) { return this[k] || null; } }));
		wrap(HTMLFormControlsCollection.prototype, "namedItem", () => ({ value(k) { return this[k] || null; } }));
		const d = document.getElementById("d"), form = document.forms[0];
		attempt("wrapped", () => {
			d.innerHTML = "<b>x</b>";
			const got = [d.getAttribute("title"), d.getAttributeNode("title").value, d.getAttributeNodeNS(null, "title").value, d.innerHTML, form.children.b.id, form.children.namedItem("a").id,
				form.elements.b.id, form.elements.namedItem("r").length, form.elements.none, d.attributes.none].join();
			return got === "t,t,t,<b>x</b>,a,a,a,2,," ? undefined : got;
		});
		</script>`}, nil)
	if got := eval(t, p, `errors.join("\n")`); got != "" {
		t.Error(got)
	}
}
