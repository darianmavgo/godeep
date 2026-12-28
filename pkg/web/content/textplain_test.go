package content

import (
	"context"
	"strings"
	"testing"
)

// The short ways of textContent and importNode leave everything as the whole way does.
func TestShortTextAndCopies(t *testing.T) {
	p, err := LoadHTML(context.Background(), "https://example.test/", `<!doctype html><body><div id=a>one<b>two</b></div><div id=e></div><template id=t><x-one id=o></x-one><p>x</p></template><input id=i><script>
	const $ = (i) => document.getElementById(i), L = [];
	customElements.define('x-one', class extends HTMLElement { constructor() { super(); L.push('made'); } connectedCallback() { L.push('in'); } disconnectedCallback() { L.push('out'); } });
	</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, c := range []struct{ js, want string }{
		{`globalThis.a = $('a'); globalThis.k = a.childNodes; var was = k.length; a.textContent = 'x'; [was, k.length, a.innerHTML].join()`, "2,1,x"},
		{`a.textContent = ''; [a.firstChild, k.length].join()`, ",0"},
		{`a.textContent = null; a.textContent = undefined; a.innerHTML`, ""},
		{`a.textContent = { toString() { L.push('s'); return 'o'; } }; L.splice(0).join() + a.innerHTML`, "so"},
		{`a.innerHTML = '<i>q</i>r'; var r = new Range(); r.setStart(a.firstChild.firstChild, 1); r.setEnd(a, 2); a.textContent = 'n'; [r.startContainer === a, r.startOffset, r.endOffset].join()`, "true,0,0"},
		{`a.innerHTML = '<i>q</i>r'; var it = document.createNodeIterator(a); it.nextNode(); it.nextNode(); it.nextNode(); a.textContent = 'n'; it.referenceNode === a`, "true"},
		{`var mo = new MutationObserver(() => {}); mo.observe($('e'), { childList: true }); $('e').textContent = 'm'; var rec = mo.takeRecords(); mo.disconnect(); [rec.length, rec[0].addedNodes.length].join()`, "1,1"},
		{`L.length = 0; globalThis.c = document.importNode($('t').content, true); [L.splice(0).join(), c.ownerDocument === document, c.firstChild.ownerDocument === document, c.childNodes.length].join()`, "made,true,true,2"},
		{`a.replaceChildren(c); a.textContent = 'gone'; L.join()`, "in,out"},
		{`var far = document.implementation.createHTMLDocument(''); L.length = 0; const f = far.importNode($('t').content, true); [L.length, f.ownerDocument === far, f.firstChild.ownerDocument === far].join()`, "0,true,true"},
		{`var o = document.importNode($('t'), false); [o.content.childNodes.length, o.ownerDocument === document].join()`, "0,true"},
		{`$('i').focus(); var w = document.createElement('div'); document.body.append(w); w.append($('i')); $('i').focus(); w.textContent = ''; document.activeElement === document.body`, "true"},
		{`document.textContent = 'x'; document.documentElement.localName`, "html"},
	} {
		got, err := p.EvalConsole(c.js)
		if err != nil || strings.Trim(got, `"`) != c.want {
			t.Errorf("%s: %s %v, want %q", c.js, got, err, c.want)
		}
	}
}
