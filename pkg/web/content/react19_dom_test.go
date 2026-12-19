package content

import (
	"context"
	"testing"
)

func TestReact19HydrationPrimitivesAndFrameDirty(t *testing.T) {
	html := `<!doctype html><html lang="en" dir="ltr" data-theme="light"><body>
		<div id="app"></div>
		<script>
			// 1. React 19 root hydration clears attributes using a live NamedNodeMap + removeAttributeNode.
			const el = document.documentElement;
			let removed = 0;
			for (let attrs = el.attributes; attrs.length;) {
				el.removeAttributeNode(attrs[0]);
				removed++;
				if (removed > 20) throw new Error("live attributes loop did not shrink");
			}
			if (removed !== 3 || el.attributes.length !== 0) {
				throw new Error("expected 3 removed attributes, got " + removed + " remaining=" + el.attributes.length);
			}

			// 2. ECMA-402 Intl.DateTimeFormat / NumberFormat / Collator must be callable without new.
			const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
			if (!tz) throw new Error("missing resolved timeZone");
			if (Intl.NumberFormat().format(42) !== "42") throw new Error("NumberFormat call failed");
			if (Intl.Collator().compare("a", "b") >= 0) throw new Error("Collator call failed");

			// 3. Mutating DOM then reading getBoundingClientRect() must still leave frameDirty=true
			//    so browser.Session repaints the updated layout.
			const h1 = document.createElement("h1");
			h1.textContent = "Happening now.";
			document.getElementById("app").appendChild(h1);
			const r = h1.getBoundingClientRect();
			if (r.height <= 0) throw new Error("expected laid out h1 height > 0");
		</script>
	</body></html>`
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", html, Options{
		ViewportWidth: 800,
	})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	if len(p.JSErrors) > 0 {
		t.Fatalf("unexpected JS errors: %v", p.JSErrors)
	}
	if !p.ConsumeDOMChanged() {
		t.Fatalf("expected ConsumeDOMChanged()=true even after JS called getBoundingClientRect()")
	}
	if p.ConsumeDOMChanged() {
		t.Fatalf("expected second ConsumeDOMChanged()=false after consumption")
	}
}
