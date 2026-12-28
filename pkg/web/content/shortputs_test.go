package content

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/darianmavgo/gomium/web/dom"
)

// Elements that scripts put into others take a short way if nothing follows from it. The
// same changes made the whole way have the same outcome, and call back the same.
func TestShortPutsAsWhole(t *testing.T) {
	const doc = `<!doctype html><body><form id=f></form><div id=a></div><template id=t><x-one></x-one><p>x<x-field></x-field></p><style>p { top: 1px }</style></template><script>
	const L = [], all = [], say = (e, w) => L.push(e.localName + e.no + w);
	let no = 0;
	class One extends HTMLElement { constructor() { super(); this.no = no++; this.attachShadow({ mode: 'open' }).innerHTML = '<slot></slot>'; say(this, 'made'); this.shadowRoot.firstChild.onslotchange = () => say(this, 'slots'); }
		connectedCallback() { say(this, 'in' + this.childNodes.length); } disconnectedCallback() { say(this, 'out'); } adoptedCallback() { say(this, 'moved'); } }
	class Field extends HTMLElement { static formAssociated = true; constructor() { super(); this.no = no++; this.attachInternals(); say(this, 'made'); }
		connectedCallback() { say(this, 'in'); } formAssociatedCallback(f) { say(this, 'form' + (f ? f.id : f)); } formDisabledCallback(d) { say(this, 'off' + d); } }
	customElements.define('x-one', One); customElements.define('x-field', Field);
	const TAGS = ['div', 'p', 'x-one', 'x-field', 'form', 'fieldset', 'legend', 'style', 'input', 'select', 'option', 'img', 'li', 'template', 'span', 'picture', 'source', 'x-late', 'button'];
	const far = document.implementation.createHTMLDocument('');
	function go(seed, n, observed) {
		const r = (k) => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return (seed >> 8) % k; };
		all.length = 0; all.push(document.getElementById('a'), document.getElementById('f'));
		const mo = new MutationObserver((l) => L.push('heard' + l.length)); if (observed) mo.observe(all[0], { childList: true, subtree: true });
		const out = [], pick = () => all[r(all.length)];
		for (let i = 0; i < n; i++) {
			let e;
			switch (r(9)) {
			case 0: case 1: case 2: e = document.createElement(TAGS[r(TAGS.length)]); if (e.localName === 'input') { e.type = 'radio'; e.name = 'n'; e.checked = true; } if (e.localName === 'fieldset') e.disabled = r(2) === 1; if (e.localName === 'form') e.id = 'f' + i; if (e.localName === 'style') e.textContent = 'li { left: ' + i + 'px }'; all.push(e); break;
			case 3: all.push(document.createDocumentFragment()); break;
			case 4: all.push(r(2) ? document.importNode(document.getElementById('t').content, true) : document.getElementById('t').content.cloneNode(true)); break;
			case 5: { const p = pick(); if (p.parentNode && p !== all[0] && p !== all[1]) { p.parentNode.removeChild(p); break; } }
			case 6: { const p = pick(), c = pick(); if (c !== all[0] && c !== all[1]) try { p.appendChild(c); } catch (e) { L.push(e.name); } break; }
			case 7: { const p = pick(), c = pick(); if (c !== all[0] && c !== all[1]) try { p.insertBefore(c, p.childNodes[r(p.childNodes.length + 1)] || null); } catch (e) { L.push(e.name); } break; }
			case 8: { const p = r(4) ? pick() : far.body; try { p.appendChild(document.createTextNode('t' + i)); if (r(6) === 0 && all.length > 4) { const x = all[2 + r(all.length - 2)]; if (x.nodeType === 1) far.adoptNode(x); } } catch (e) { L.push(e.name); } break; }
			}
			if (observed && r(5) === 0) L.push('records' + mo.takeRecords().map((m) => m.addedNodes.length + '/' + m.removedNodes.length).join());
			L.push('|');
		}
		mo.disconnect();
		for (const e of all) out.push(e.nodeType === 1 ? e.outerHTML + (e.localName === 'input' ? e.checked : '') + (e.form ? e.form.id : '') + e.isConnected + (e.sheet ? 'sheet' : '') + (e.localName === 'select' ? e.selectedIndex : '') + (e.ownerDocument === document) : e.childNodes.length);
		return out.join('\n') + '\n' + L.splice(0).join(' ') + ' ' + document.styleSheets.length + ' ' + document.querySelectorAll('li, p').length;
	}
	customElements.whenDefined('x-late');
	</script>`
	open := func(whole bool) *Page {
		p, err := LoadHTML(context.Background(), "https://example.test/", doc, nil)
		if err != nil {
			t.Fatal(err)
		}
		if whole {
			p.JSDOM.Before = func(string, *dom.Node) {}
		}
		return p
	}
	for seed := 1; seed <= 150; seed++ {
		short, whole := open(false), open(true)
		for turn := range 3 { // and what waited for the end of the script before
			js := fmt.Sprintf(`go(%d, 90, %v)`, seed*10+turn, seed%3 == 0)
			got, err := short.EvalConsole(js)
			want, werr := whole.EvalConsole(js)
			if err != nil || werr != nil {
				t.Fatal(seed, err, werr)
			}
			if got != want {
				a, b := strings.Fields(got), strings.Fields(want)
				i := 0
				for i < len(a) && i < len(b) && a[i] == b[i] {
					i++
				}
				t.Fatalf("seed %d, turn %d, word %d: %q, the whole way %q", seed, turn, i, a[max(0, i-6):min(i+6, len(a))], b[max(0, i-6):min(i+6, len(b))])
			}
		}
		short.Close()
		whole.Close()
	}
}
