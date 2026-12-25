package content

import "testing"

// The classes of an element are a set that scripts walk, by number too. The
// answers are Chromium 162's.
func TestTokenLists(t *testing.T) {
	p := loadHTML(t, `<!doctype html><html class="a b a  c b"><body><p id=p></p></body></html>`)
	evals(t, p, [][2]string{
		{`Array.from(document.documentElement.classList).join() + [...document.documentElement.classList].length`, `a,b,c3`},
		{`var l = document.documentElement.classList; [l.length, l[0], l[2], l[3], l.item(1), l.item(9), [].map.call(l, (c) => c + c), l.value].join("|")`, "3|a|c||b||aa,bb,cc|a b a  c b"},
		{`var o = []; l.value = "x y z"; for (const c of l) { o.push(c); l.remove("x"); } o.join()`, "x,z"},
		{`l.value = "x  y x z"; l.add("y"); l.value`, "x y z"},
		{`l.replace("z", "x") + l.value`, "truex y"},
		{`l.value = "x y z"; l.replace("x", "z") + l.value + l.replace("q", "z") + l.value`, "truez yfalsez y"},
		{`l.toggle("y") + l.value + l.toggle("y") + l.value + l.toggle("w", false) + l.value`, "falseztruez yfalsez y"},
		{`p.classList.remove("a"); p.hasAttribute("class") + ""`, "false"},
		{`p.classList.toggle("a"); p.classList.remove("a"); p.outerHTML`, `<p id="p" class=""></p>`},
	})
}

// Scripts take the getter of document from the window, for the windows of frames.
func TestWindowDescriptors(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><iframe id=f></iframe></body>`)
	evals(t, p, [][2]string{
		{`var d = Object.getOwnPropertyDescriptor(window, "document"); [Object.keys(d), typeof d.get, d.set, d.enumerable, d.configurable, d.get.name].join("|")`, "get,set,enumerable,configurable|function||true|false|get document"},
		{`[d.get.call(window) === document, d.get.call(undefined) === document, d.get.call(f.contentWindow) === f.contentDocument].join()`, "true,true,true"},
		{`try { d.get.call({}) } catch (e) { e.name + ": " + e.message }`, "TypeError: Illegal invocation"},
		{`["window", "document", "top"].map((k) => typeof Reflect.getOwnPropertyDescriptor(window, k).get + typeof Object.getOwnPropertyDescriptors(window)[k].get).join()`, "functionfunction,functionfunction,functionfunction"},
		{`[["closed"], ["self", 1], ["scrollX", 1], ["performance", 1], ["trustedTypes"]].map(([k, s]) => { const x = Object.getOwnPropertyDescriptor(window, k); return typeof x.get === "function" && typeof x.set === (s ? "function" : "undefined") && x.enumerable && x.configurable; }).join()`, "true,true,true,true,true"},
		{`window.status = "s"; const was = window.performance; window.performance = 5; const r = [status, performance].join(); window.performance = was; r`, "s,5"},
		// The page's functions work on the objects of its frames.
		{`var w = f.contentWindow; performance.setResourceTimingBufferSize.call(w.performance, 1000) + "" + (Document.prototype.createElement.call(w.document, "p").ownerDocument === w.document)`, "undefinedtrue"},
		{`(Object.getOwnPropertyDescriptor(Document.prototype, "body").get.call(w.document) === w.document.body) + "" + Map.prototype.get.apply(new w.Map([[1, 2]]), [1]) + Reflect.apply(Object.getOwnPropertyDescriptor(window, "closed").get, w, [])`, "true2false"},
		{`d.get.toString() + typeof __showGetter`, "function get document() { [native code] }undefined"},
	})
}

// Pages replace the methods of Node by their own, which call the first ones and
// others: what a method does by itself isn't to come there.
func TestMethodsKeepToThemselves(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><div id=a><b></b></div></body>`)
	evals(t, p, [][2]string{{`(() => {
	const seen = new Set(); let top = "";
	for (const C of [Node, Element, Document, DocumentFragment, CharacterData]) for (const k of Object.getOwnPropertyNames(C.prototype)) {
		const d = Object.getOwnPropertyDescriptor(C.prototype, k), f = d.value;
		if (k === "constructor" || typeof f !== "function") continue;
		C.prototype[k] = function (...a) { if (top) { seen.add(top + " calls " + k); return Reflect.apply(f, this, a); } top = k; try { return Reflect.apply(f, this, a); } finally { top = ""; } };
	}
	const x = document.createElement("i"), t = document.createTextNode("t"), f = document.createDocumentFragment();
	a.insertBefore(x, a.firstChild); a.appendChild(t); f.appendChild(document.createElement("u")); a.insertBefore(f, null); a.replaceChild(document.createElement("s"), x); a.removeChild(t);
	a.append("x", document.createElement("em")); a.prepend("y"); a.innerHTML = "<p>1</p>"; a.textContent = "z"; a.before("q"); a.after("r"); a.replaceChildren(); a.insertAdjacentHTML("beforeend", "<b>1</b>");
	a.insertAdjacentText("afterbegin", "2"); a.firstChild.splitText(0); a.setAttribute("class", "k"); a.cloneNode(true); a.firstChild.replaceWith("n", "m"); a.remove(); const other = document.implementation.createHTMLDocument("x"); other.write("<p>1</p>"); other.title = "y"; other.body.innerText = "a\\nb";
	return [...seen].join(", ");
})()`, ""}})
}
