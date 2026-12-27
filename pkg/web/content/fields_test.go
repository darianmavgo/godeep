package content

import (
	"fmt"
	"testing"
)

// TestFieldsAreTold changes a page at random and looks after each step whether
// every form-associated custom element was last told the form that it has and
// whether it is disabled.
func TestFieldsAreTold(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://x.test/", `<!doctype html><body><div id=top></div>`, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := p.EvalConsole(`
		var top0 = document.getElementById("top"), all = [], seed = 0, told = 0, steps = 0;
		var rnd = (n) => { seed = (seed * 1103515245 + 12345) % 2147483648; return Math.floor(seed / 65536) % n; };
		class F extends HTMLElement {
			static formAssociated = true;
			constructor() { super(); this.in = this.attachInternals(); this.form0 = null; this.off0 = false; all.push(this); }
			formAssociatedCallback(f) { told++; this.form0 = f; }
			formDisabledCallback(d) { told++; this.off0 = d; }
		}
		customElements.define("x-f", F);
		var tags = ["div", "form", "fieldset", "legend", "x-f", "x-f", "x-f", "span"];
		var make = (deep) => {
			const e = document.createElement(tags[rnd(tags.length)]);
			if (e.localName === "form" && rnd(2)) e.id = "f" + rnd(3);
			if (e.localName === "fieldset" && rnd(2)) e.disabled = true;
			if (e.localName === "x-f" && !rnd(3)) e.setAttribute("form", "f" + rnd(3));
			if (e.localName === "x-f" && !rnd(5)) e.setAttribute("disabled", "");
			for (let n = deep ? rnd(4) : 0; n > 0; n--) e.append(make(deep - 1));
			return e;
		};
		var loose = document.createElement("div");
		var some = () => { const l = [top0, loose, ...top0.querySelectorAll("*"), ...loose.querySelectorAll("*")]; return l[rnd(l.length)]; };
		var frag = () => { const f = new DocumentFragment(); for (let n = rnd(4); n > 0; n--) f.append(rnd(3) ? make(2) : some()); f.contains(top0) || f.contains(loose); return f; };
		var movable = (e) => e !== top0 && e !== loose;
		var step = () => {
			const at = some(), e = some();
			switch (rnd(12)) {
			case 0: at.append(make(3)); break;
			case 1: at.insertBefore(make(2), at.firstChild); break;
			case 2: case 3: { const f = new DocumentFragment(); for (let n = rnd(4); n > 0; n--) f.append(make(2)); at.insertBefore(f, at.childNodes[rnd(at.childNodes.length + 1)] || null); break; }
			case 4: { const f = new DocumentFragment(); if (movable(e) && !e.contains(at)) f.append(e); f.append(make(1)); at.append(f); break; }
			case 5: if (movable(e)) { const f = new DocumentFragment(); f.append(make(2), make(1)); e.parentNode.replaceChild(f, e); } break;
			case 6: if (movable(e) && rnd(2)) e.remove(); break;
			case 7: if (movable(e) && !e.contains(at)) at.insertBefore(e, at.firstChild); break;
			case 8: if (e.localName === "fieldset") e.disabled = !e.disabled; else if (e.localName === "form") { if (rnd(2)) e.id = "f" + rnd(3); else e.removeAttribute("id"); } break;
			case 9: if (e.localName === "x-f") [() => e.setAttribute("form", "f" + rnd(3)), () => e.removeAttribute("form"), () => e.toggleAttribute("form"), () => e.setAttributeNS(null, "form", "f1"), () => e.hasAttribute("form") && e.attributes.removeNamedItem("form"), () => e.toggleAttribute("disabled")][rnd(6)](); break;
			case 10: { const c = e.cloneNode(true); if (movable(e)) at.append(c); break; }
			case 11: if (rnd(2)) at.innerHTML = "<x-f></x-f><form id=f2><x-f></x-f></form><x-f form=f2></x-f>"; else at.replaceChildren(make(2), make(2)); break;
			}
			steps++;
		};
		var wrong = () => {
			for (const e of [top0, loose].flatMap((r) => [...r.querySelectorAll("x-f")])) {
				if (e.form0 !== e.in.form) return "form of " + e.outerHTML + ": told " + e.form0?.outerHTML + ", has " + e.in.form?.outerHTML;
				if (e.off0 !== e.matches(":disabled")) return "disabled of " + e.outerHTML + " in " + e.parentNode.outerHTML + ": told " + e.off0;
			}
			return "";
		};
		0`); err != nil {
		t.Fatal(err)
	}
	for seed := range 25 {
		v, err := p.EvalConsole(fmt.Sprintf(`(() => { seed = %d; top0.replaceChildren(); loose.replaceChildren(); for (let i = 0; i < 30; i++) { step(); const w = wrong(); if (w) return "seed %d, step " + i + ": " + w; } return ""; })()`, seed+1, seed+1))
		if err != nil {
			t.Fatal(err)
		}
		if s := fmt.Sprint(v); s != `""` {
			t.Fatal(s)
		}
	}
	v, err := p.EvalConsole(`steps + " steps, told " + told`)
	t.Log(v, err)
}
