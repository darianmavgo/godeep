package content

import (
	"context"
	"testing"
)

// Pages put their own properties over those of elements, and React's do it twice.
func TestPagesRedefineProperties(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://spa.test/", `<!doctype html><body><input type=checkbox id=c>`, Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.EvalV8(context.Background(), `(() => {
		const fixed = [];
		for (const n of Object.getOwnPropertyNames(globalThis)) {
			if (!/^(HTML|SVG)\w*Element$|^(Element|Node|Document|Image|Option|Event)$/.test(n)) continue;
			const ds = Object.getOwnPropertyDescriptors(globalThis[n].prototype);
			// Constants can't be changed in Chrome either.
			for (const k in ds) if (!ds[k].configurable && !/^[A-Z_]+$/.test(k)) fixed.push(n + "." + k);
		}
		const P = HTMLInputElement.prototype;
		for (let i = 0; i < 2; i++) {
			const d = Object.getOwnPropertyDescriptor(P, "checked");
			Object.defineProperty(P, "checked", { ...d, get() { return d.get.call(this) } });
		}
		c.checked = true;
		return fixed.join() + c.checked + ("checked" in P) + Object.keys(P).includes("checked");
	})()`)
	if err != nil || got != "truetruetrue" {
		t.Fatalf("%s, %v", got, err)
	}
}

// A click takes a check box out of the mixed state, unless a script cancels it.
func TestMixedCheckBox(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://spa.test/", `<!doctype html><style>#c:indeterminate{margin-left:77px}</style><body><input type=checkbox id=c>`, Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.EvalV8(context.Background(), `(() => {
		const at = () => c.indeterminate + " " + c.matches(":indeterminate") + " " + getComputedStyle(c).marginLeft + "; ";
		let s = at();
		c.indeterminate = true;
		s += at();
		c.addEventListener("click", (e) => e.preventDefault(), { once: true });
		c.click();
		s += at();
		c.click();
		return s + at() + c.checked;
	})()`)
	const on = "true true 77px; "
	if err != nil || got != "false false 4px; "+on+on+"false false 4px; true" {
		t.Fatalf("%s, %v", got, err)
	}
}
