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

func TestCustomElementsUpgradeAttrCallbackImportNodeAndDocumentAll(t *testing.T) {
	html := `<!doctype html><html><body>
		<pre-el id="pre" data-x="init"></pre-el>
		<template id="tpl"><tpl-el data-x="from-tpl"></tpl-el></template>
		<div id="out"></div>
		<script>
			const log = [];
			class PreEl extends HTMLElement {
				static get observedAttributes() { return ["data-x"]; }
				attributeChangedCallback(name, oldVal, newVal) {
					log.push("attr:" + name + ":" + oldVal + "->" + newVal);
				}
				connectedCallback() { log.push("conn"); }
			}
			customElements.define("pre-el", PreEl);
			const pre = document.getElementById("pre");
			pre.setAttribute("data-x", "next");
			pre.removeAttribute("data-x");

			class TplEl extends HTMLElement {
				static get observedAttributes() { return ["data-x"]; }
				attributeChangedCallback(n, o, v) { log.push("tpl:" + v); }
			}
			customElements.define("tpl-el", TplEl);
			const frag = document.importNode(document.getElementById("tpl").content, true);
			const upgradedInFrag = frag.firstElementChild instanceof TplEl;

			const docAllDistinctFromUndefined = (undefined === document.all) === false && document.all === document.all && document.all.length > 0;
			const ttOK = trustedTypes.getPropertyType("div", "innerHTML") === "TrustedHTML" &&
				trustedTypes.getPropertyType("script", "src") === "TrustedScriptURL" &&
				trustedTypes.getPropertyType("div", "hidden") === null &&
				trustedTypes.getAttributeType("iframe", "srcdoc") === "TrustedHTML" &&
				trustedTypes.getAttributeType("div", "onclick") === "TrustedScript";

			document.getElementById("out").textContent = JSON.stringify({
				log,
				upgradedInFrag,
				docAllDistinctFromUndefined,
				ttOK,
			});
		</script>
	</body></html>`
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", html, Options{ViewportWidth: 400})
	if err != nil {
		t.Fatalf("LoadHTMLWithOptions: %v", err)
	}
	if len(p.JSErrors) > 0 {
		t.Fatalf("JS errors: %v", p.JSErrors)
	}
	want := `{"log":["attr:data-x:null->init","conn","attr:data-x:init->next","attr:data-x:next->null","tpl:from-tpl"],"upgradedInFrag":true,"docAllDistinctFromUndefined":true,"ttOK":true}`
	if got := p.Doc.ByID("out").TextContent(); got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}
