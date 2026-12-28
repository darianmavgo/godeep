package content

import (
	"fmt"
	"testing"

	"github.com/darianmavgo/gomium/web/dom"
)

// TestShortWay makes the same random changes in two pages. One may make them in the short
// way (js/domshort.go), and in the other somebody hears of each, so that it can't. After each
// step both must be the same in all that scripts can see.
func TestShortWay(t *testing.T) {
	const src = `<!doctype html><style>.a{height:7px}.b{padding:3px}li{height:11px}</style><body><div id=top></div><input id=in>`
	var pages [2]*Page
	for i := range pages {
		p, err := LoadHTMLWithOptions(t.Context(), "https://x.test/", src, Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		pages[i] = p
		if _, err := p.EvalConsole(shortWay); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			p.JSDOM.Before = func(string, *dom.Node) {}
		}
	}
	for seed := range 120 {
		for step := range 40 {
			var got [2]string
			for i, p := range pages {
				v, err := p.EvalConsole(fmt.Sprintf(`if (%d === 0) begin(%d); step()`, step, seed+1))
				if err != nil {
					t.Fatal(err)
				}
				got[i] = fmt.Sprint(v)
			}
			if got[0] != got[1] {
				t.Fatalf("seed %d, step %d:\nshort %s\nlong  %s", seed+1, step, got[0], got[1])
			}
		}
	}
}

const shortWay = `
	var top0 = document.getElementById("top"), loose, seed = 0, log = [], range, walk, lists, eyes = [], no = 0;
	var rnd = (n) => { seed = (seed * 1103515245 + 12345) % 2147483648; return Math.floor(seed / 65536) % n; };
	customElements.define("x-c", class extends HTMLElement {
		static observedAttributes = ["class", "k"];
		connectedCallback() { log.push("+" + this.no); }
		disconnectedCallback() { log.push("-" + this.no); }
		attributeChangedCallback(n, a, b) { log.push(n + a + b); }
	});
	var tags = ["div", "ul", "li", "b", "span", "x-c", "input", "slot", "template", "select", "option", "p"];
	var make = (deep) => {
		const k = rnd(9);
		if (k === 0) return document.createTextNode("t" + rnd(9));
		if (k === 1) return document.createComment("c");
		const e = document.createElement(tags[rnd(tags.length)]);
		e.no = ++no;
		if (!rnd(3)) e.className = rnd(2) ? "a" : "a b";
		if (!rnd(6)) e.id = "i" + rnd(3);
		if (!rnd(6)) e.setAttribute("slot", "s");
		if (e.localName === "slot" && rnd(2)) e.name = "s";
		if (e.localName === "div" && !rnd(4)) e.attachShadow({ mode: "open" }).append(document.createElement("slot"), "in");
		for (let n = deep ? rnd(4) : 0; n > 0; n--) e.appendChild(make(deep - 1));
		return e;
	};
	var all = () => { const out = []; const go = (n) => { out.push(n); if (n.shadowRoot) go(n.shadowRoot); for (const c of n.childNodes) go(c); }; go(top0); go(loose); return out; };
	var some = (elements) => { const l = all().filter((n) => !elements || n.nodeType === 1); return l[rnd(l.length)]; };
	var place = () => { const l = all().filter((n) => n.nodeType === 1 || n.nodeType === 11); return l[rnd(l.length)]; };
	var movable = (e) => e !== top0 && e !== loose && e.nodeType !== 11;
	var begin = (s) => {
		seed = s; no = 0; log.length = 0;
		top0.replaceChildren(); loose = document.createElement("div");
		top0.append(make(3), make(3)); loose.append(make(3));
		range = walk = null;
		for (const o of eyes) o.disconnect();
		eyes = [];
		if (s % 5 < 3) {
			const o = new MutationObserver(() => {});
			o.observe(top0, { attributes: true, attributeOldValue: true, subtree: true }); o.observe(some(true), { attributes: true });
			eyes.push(o);
		}
		if (s % 5 === 1) { const o = new MutationObserver(() => {}); o.observe(some(true), { attributeFilter: ["class", "title"], subtree: true }); o.observe(some(true), { attributeFilter: ["k"], attributeOldValue: true }); eyes.push(o); }
		if (s % 5 === 2) { const o = new MutationObserver(() => {}); o.observe(loose, { childList: true, attributes: true, subtree: true }); eyes.push(o); }
		if (s % 3 === 0) { range = document.createRange(); range.setStart(top0, 1); range.setEnd(top0, 2); }
		if (s % 4 === 0) { walk = document.createNodeIterator(top0); walk.nextNode(); walk.nextNode(); walk.nextNode(); }
		lists = s % 2 ? [top0.childNodes, top0.children, document.getElementsByClassName("a"), top0.getElementsByTagName("li"), loose.childNodes] : [];
	};
	var act = () => {
		const at = place(), e = some(), el = some(true), before = at.childNodes[rnd(at.childNodes.length + 1)] || null;
		switch (rnd(20)) {
		case 0: at.appendChild(make(2)); break;
		case 1: case 2: at.insertBefore(make(1), before); break;
		case 3: { const f = document.createDocumentFragment(); for (let n = rnd(4); n > 0; n--) f.appendChild(make(1)); at.insertBefore(f, before); break; }
		case 4: if (movable(e)) e.remove(); break;
		case 5: if (movable(e)) e.parentNode.removeChild(e); break;
		case 6: if (movable(e)) at.insertBefore(e, before); break;
		case 7: el.setAttribute(["class", "id", "k", "slot", "style", "title", "hidden"][rnd(7)], ["a", "b", "s", "height:3px"][rnd(4)]); break;
		case 8: el.className = ["a", "b", "a b", ""][rnd(4)]; break;
		case 9: el.classList.add("a"); break;
		case 10: el.classList.remove("a"); break;
		case 11: return el.classList.toggle(["a", "b", "a b", ""][rnd(4)]);
		case 12: return el.classList.toggle("b", !!rnd(2));
		case 13: el.style.height = rnd(20) + "px"; break;
		case 14: if (rnd(2)) document.getElementById("in").focus(); else { const i = top0.querySelector("input"); i && i.focus(); } break;
		case 15: at.insertBefore(make(1), loose); break;
		case 16: el.removeAttribute(["class", "id", "k", "slot", "style", "TITLE", "hidden"][rnd(7)]); break;
		case 17: { const l = el.attributes, a = l[rnd(4)]; if (a) { const was = a.value; return [l.removeNamedItem(a.name) === a, a.ownerElement, a.value === was, l.length]; } break; }
		case 18: { const a = el.getAttributeNode("title") || el.getAttributeNode("class"); if (a) { a.value += "b"; return [a.value, el.attributes.getNamedItem(a.name) === a]; } break; }
		case 19: el.toggleAttribute("title"); break;
		}
	};
	var nm = (n) => (n ? n.no ?? n.nodeName + "/" + (n.parentNode ? [...n.parentNode.childNodes].indexOf(n) + "in" + n.parentNode.no : "") : null);
	var step = () => {
		let was;
		try { was = act(); } catch (e) { was = e.name + e.message; }
		const at = document.activeElement;
		return JSON.stringify([String(was), log.splice(0), eyes.map((o) => o.takeRecords().map((r) => [r.type, nm(r.target), r.attributeName, r.attributeNamespace, r.oldValue, r.addedNodes.length, r.removedNodes.length])), all().map((n) => (n.nodeType === 1 ? n.no + n.cloneNode(false).outerHTML + n.isConnected + nm(n.assignedSlot) : n.nodeType + n.data) + nm(n.nextSibling)),
			lists.map((l) => [l.length, nm(l[0]), nm(l[l.length - 1])]), [...document.querySelectorAll(".a, li, #i1")].map(nm), nm(document.getElementById("i0")), nm(document.querySelector(".b")),
			range && [nm(range.startContainer), range.startOffset, nm(range.endContainer), range.endOffset], walk && nm(walk.referenceNode), at && (at.id || at.no), top0.offsetHeight, top0.textContent,
			[...top0.querySelectorAll("*")].map((e) => e.offsetHeight + e.offsetTop)]);
	};
	0`
