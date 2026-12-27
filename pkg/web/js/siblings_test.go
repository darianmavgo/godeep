package js

import "testing"

// TestSiblings goes through children in all ways while they change, which must find the
// same as their order says.
func TestSiblings(t *testing.T) {
	r := newStyleRuntime(t)
	var got string
	evalJSON(t, r, `document.body.innerHTML = "<div id=a>x<!--c--><b></b>y<i></i><!--d--><u></u>z</div><p id=p></p>";
		const a = document.getElementById("a"), out = [];
		const check = (w) => {
			const l = [...a.childNodes], e = l.filter((n) => n.nodeType === 1);
			for (const n of l) {
				const i = l.indexOf(n), after = l.slice(i + 1), before = l.slice(0, i).reverse();
				if (n.nextSibling !== (l[i + 1] || null) || n.previousSibling !== (l[i - 1] || null)) out.push(w + " sibling " + i);
				if (n.nextElementSibling !== (after.find((m) => m.nodeType === 1) || null)) out.push(w + " next element " + i);
				if (n.previousElementSibling !== (before.find((m) => m.nodeType === 1) || null)) out.push(w + " previous element " + i);
			}
			if (a.firstElementChild !== (e[0] || null) || a.lastElementChild !== (e[e.length - 1] || null)) out.push(w + " ends");
			let n = 0;
			for (let c = a.firstElementChild; c; c = c.nextElementSibling) n++;
			if (n !== e.length) out.push(w + " count " + n);
		};
		check("first");
		const b = a.querySelector("b"), next = b.nextElementSibling;
		a.prepend(next); check("moved");
		if (next.nextElementSibling !== b) out.push("after the move");
		next.nextSibling.remove(); check("removed");
		document.getElementById("p").append(b); check("elsewhere");
		if (b.nextSibling !== null || b.nextElementSibling !== null) out.push("alone");
		const root = a.attachShadow({mode: "open"}), s = document.createElement("s");
		root.append(document.createElement("em")); root.firstChild.append(s);
		if (s.getRootNode() !== root || s.getRootNode({composed: true}) !== document) out.push("root");
		if (root.getRootNode() !== root || root.getRootNode({composed: true}) !== document || document.getRootNode() !== document) out.push("own root");
		const alone = document.createElement("q");
		if (alone.getRootNode() !== alone || alone.nextElementSibling !== null) out.push("detached");
		a.replaceChildren(); check("empty");
		return out.join() || "ok";
	`, &got)
	if got != "ok" {
		t.Error(got)
	}
}
