package content

import (
	"context"
	"runtime"
	"testing"
	"time"
)

// Elements that scripts have made and thrown away are collected, whatever kind they are and
// whether they were in the page or not.
func TestThrownAwayElements(t *testing.T) {
	p, err := LoadHTML(context.Background(), "https://example.test/", `<!doctype html><body><script>
	customElements.define('x-plain', class extends HTMLElement {});
	customElements.define('x-shadow', class extends HTMLElement { #root = this.attachShadow({ mode: 'open' }); constructor() { super(); this.#root.innerHTML = '<p>a</p>'; } connectedCallback() { this.on = 1; } });
	const add = (d) => { document.body.append(d); return d; }, el = (n) => document.createElement(n);
	const kinds = {
		plain: () => add(el('div')),
		span: () => add(el('span')),
		spanText: () => { const d = add(el('span')); d.textContent = 'a'; return d; },
		customBlock: () => { const d = add(el('x-plain')); d.style.display = 'block'; return d; },
		never: () => el('div'),
		shadow: () => { const d = el('div'); d.attachShadow({ mode: 'open' }).innerHTML = '<p>x</p>'; return add(d); },
		styled: () => { const d = el('div'); d.attachShadow({ mode: 'open' }).innerHTML = '<style>p { color: red }</style><p>x</p>'; return add(d); },
		input: () => { const d = el('input'); d.type = 'checkbox'; return add(d); },
		button: () => add(el('button')),
		custom: () => add(el('x-plain')),
		customNever: () => el('x-plain'),
		customShadow: () => add(el('x-shadow')),
	};
	let refs = [];
	function make(k) { refs = []; for (let i = 0; i < 40; i++) refs.push(kinds[k]()); }
	function drop() { const l = refs; refs = []; for (const d of l) { d.remove(); refs.push(new WeakRef(d)); } }
	function left() { globalThis.res = refs.filter((r) => r.deref()).length; }
	let turn = 0; function idle() { const t = document.createElement('b'); t.textContent = turn++; document.body.append(t); if (turn > 3) document.body.querySelector('b').remove(); }
	</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	call := func(fn string, a ...any) {
		t.Helper()
		if _, err := p.Runtime.Call(fn, a...); err != nil {
			t.Fatal(err)
		}
		p.Tick()
	}
	for _, k := range []string{"plain", "span", "spanText", "never", "shadow", "styled", "input", "button", "custom", "customBlock", "customNever", "customShadow"} {
		call("make", k)
		p.LayoutBox(800, nil)
		call("drop")
		n := int32(-1)
		for i := 0; i < 30 && (n < 0 || n > 2); i++ {
			call("idle")
			call("idle")
			p.LayoutBox(800, nil)
			runtime.GC()
			time.Sleep(5 * time.Millisecond)
			call("left")
			v, _ := p.Runtime.V8().GetGlobal("res")
			n = int32(v.ToNumber())
		}
		if n > 2 {
			t.Errorf("%s: %d of 40 elements are still there", k, n)
		}
	}
}
