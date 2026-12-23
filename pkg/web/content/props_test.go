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
			for (const k in ds) if (!ds[k].configurable) fixed.push(n + "." + k);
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
