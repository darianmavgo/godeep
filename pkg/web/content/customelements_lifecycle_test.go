package content

import (
	"context"
	"testing"
)

func TestCustomElementSingleConnectedAndDisconnectedCallbacks(t *testing.T) {
	html := `<!doctype html><html><body>
		<div id="host"></div>
		<div id="log"></div>
		<script>
			const events = [];
			class DemoBox extends HTMLElement {
				connectedCallback() { events.push("C"); }
				disconnectedCallback() { events.push("D"); }
			}
			customElements.define("demo-box", DemoBox);
			const el = document.createElement("demo-box");
			document.getElementById("host").appendChild(el);
			el.remove();
			// Also test DocumentFragment insertion when no MutationObserver is active.
			const frag = document.createDocumentFragment();
			frag.appendChild(document.createElement("demo-box"));
			document.getElementById("host").appendChild(frag);
			document.getElementById("log").textContent = events.join("");
		</script>
	</body></html>`
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", html, Options{ViewportWidth: 400})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	if len(p.JSErrors) > 0 {
		t.Fatalf("JS errors: %v", p.JSErrors)
	}
	if got := p.Doc.ByID("log").TextContent(); got != "CDC" {
		t.Fatalf("expected lifecycle sequence 'CDC', got %q", got)
	}
}
