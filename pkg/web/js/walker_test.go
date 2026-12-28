package js

import "testing"

// TestWalker: a TreeWalker without a filter goes from node to node in one step, and finds
// what one with a filter that takes all of them does.
func TestWalker(t *testing.T) {
	r := newStyleRuntime(t)
	var got string
	evalJSON(t, r, `document.body.innerHTML = "<div id=a>x<!--c--><b>1<i><!--d--></i></b>y<svg><g/></svg><u></u>z</div><p id=p><template>t<b></b></template><q>q</q></p>";
		const out = [], $ = (id) => document.getElementById(id);
		$("p").append(document.createProcessingInstruction("pi", "x"));
		$("a").attachShadow({mode: "open"}).innerHTML = "<em>shadow</em>";
		const part = document.createDocumentFragment();
		part.append(document.createElement("s"), "text", document.createComment("end"));
		const nodes = [document, document.body, $("a"), $("p"), $("a").firstChild, $("a").querySelector("i"), $("a").shadowRoot, part, part.lastChild];
		for (const root of nodes) for (const what of [0xffffffff, 1, 4, 5, 128, 129, 64, 256, 1024, 0]) for (const at of [root, ...nodes]) {
			const a = document.createTreeWalker(root, what), b = document.createTreeWalker(root, what, () => 1);
			a.currentNode = b.currentNode = at;
			for (let i = 0; i < 60; i++) {
				const x = a.nextNode(), y = b.nextNode();
				if (x !== y || a.currentNode !== b.currentNode) { out.push([root.nodeName, what, at.nodeName, i, x && x.nodeName, y && y.nodeName].join(" ")); break; }
				if (!x) break;
			}
		}
		const w = document.createTreeWalker($("a"), 129), seen = [];
		while (w.nextNode()) { seen.push(w.currentNode.nodeName); if (w.currentNode.nodeName === "B") w.currentNode.querySelector("i").remove(); }
		if (seen.join() !== "#comment,B,svg,g,U") out.push("while it changes: " + seen);
		return out.slice(0, 5).join("; ") || "ok";
	`, &got)
	if got != "ok" {
		t.Error(got)
	}
}
