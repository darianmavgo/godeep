package content

import "testing"

const domRules = `<!doctype html><body><div id=host><b id=in>x</b></div><form id=outer></form><script>
	const err = (f) => { try { f(); return "none"; } catch (e) { return e.name; } };
	const later = (f) => { f(); return new Promise((r) => setTimeout(r, 0)); };
	const n = (x) => x === window ? "window" : x === null || x === undefined ? String(x) : x.id || x.nodeName;
	const root = host.attachShadow({ mode: "open" });
	root.innerHTML = "<p id=p><slot id=s></slot><i id=i></i></p>";
	const s = root.getElementById("s"), i = root.getElementById("i");
	const heard = [];
	const hear = (ev) => heard.push(n(ev.currentTarget) + ev.eventPhase + n(ev.target));
	const all = [window, document, host, root, s, i, document.getElementById("in")];
	for (const t of all) for (const c of [true, false]) t.addEventListener("x", hear, c);
	const send = (t, init) => { heard.length = 0; const e = new Event("x", init); t.dispatchEvent(e); return heard.join(" ") + " | " + n(e.target) + " " + e.composedPath().length; };
</script>`

// TestEventsInShadowTrees has what the rules of the DOM and Chromium's
// EventDispatcher say: who hears an event, in which phase and with which target.
func TestEventsInShadowTrees(t *testing.T) {
	p := loadHTML(t, domRules)
	evals(t, p, [][2]string{
		{`send(i, {})`, "#document-fragment1i i2i i2i | null 0"},
		{`send(i, { bubbles: true, composed: true })`, "window1host #document1host host2host #document-fragment1i i2i i2i #document-fragment3i host2host #document3host window3host | host 0"},
		{`send(i, { composed: true })`, "window1host #document1host host2host #document-fragment1i i2i i2i host2host | host 0"},
		{`send(document.getElementById("in"), { bubbles: true })`, "window1in #document1in host1in #document-fragment1in s1in in2in in2in s3in #document-fragment3in host3in #document3in window3in | in 0"},
		{`let path; i.addEventListener("y", (e) => { path = e.composedPath().map(n).join(); }); i.dispatchEvent(new Event("y", { composed: true })); path`, "i,p,#document-fragment,host,BODY,HTML,#document,window"},
		{`{ const d = document.createElement("div"), r = d.attachShadow({ mode: "closed" }), b = r.appendChild(document.createElement("b")); let l; d.addEventListener("y", (e) => { l = e.composedPath().map(n).join(); }); b.dispatchEvent(new Event("y", { composed: true })); l }`, "DIV"},
		{`{ const f = document.createElement("form"); let k = 0; outer.append(f); outer.addEventListener("reset", () => k++); f.reset(); f.dispatchEvent(new Event("reset", { bubbles: true })); k }`, "0"},
	})
}

// TestSlots is about slots that scripts fill and the event slotchange.
func TestSlots(t *testing.T) {
	p := loadHTML(t, domRules+`<script>
		const out = [], h = document.createElement("div"), r = h.attachShadow({ mode: "open", slotAssignment: "manual" });
		r.innerHTML = "<slot id=a></slot><slot id=b></slot>";
		const [a, b] = r.children, one = h.appendChild(document.createElement("u")), two = h.appendChild(document.createElement("q"));
		one.id = "one"; two.id = "two";
		r.addEventListener("slotchange", (e) => out.push(n(e.target) + ":" + e.target.assignedNodes().map(n)));
		const named = [];
		root.addEventListener("slotchange", (e) => named.push(n(e.target)));
		(async () => {
			await later(() => a.assign(two, one));
			await later(() => b.assign(one));
			await later(() => a.assign(two));
			await later(() => b.remove());
			document.title = out.join(" ") + " " + n(one.assignedSlot) + " " + r.slotAssignment;
			await later(() => host.append("text"));
			await later(() => s.append("instead"));
			await later(() => { s.name = "other"; });
			await later(() => { host.firstChild.slot = "other"; });
			await later(() => s.remove());
			document.title += "; " + named.join(" ");
		})();
	</script>`)
	evals(t, p, [][2]string{
		{`document.title`, "a:two,one a:two b:one null manual; s s s"},
		{`err(() => host.attachShadow({ mode: "open", slotAssignment: "other" }))`, "TypeError"},
	})
}

// TestNodeRules is about class lists, observers and the functions that put
// several nodes at once.
func TestNodeRules(t *testing.T) {
	p := loadHTML(t, domRules)
	evals(t, p, [][2]string{
		{`{ const e = document.createElement("p"), l = e.classList; e.className = " a  b a "; const o = [l.length, l[1], l[2]]; l.add("c", "a"); o.push(e.className); l.toggle("b"); o.push(e.className, l.replace("a", "c"), e.className, l.replace("x", "y")); l.remove("c"); o.push("[" + e.className + "]"); o.join() }`, "2,b,,a b c,a c,true,c,false,[]"},
		{`{ const l = document.body.classList; [err(() => l.add("")), err(() => l.add("a b")), err(() => l.toggle("a\u00a0b")), err(() => l.replace(" ", "")), err(() => l.supports("a")), document.body.className].join() }`, "SyntaxError,InvalidCharacterError,none,SyntaxError,TypeError,a\u00a0b"},
		{`{ const o = new MutationObserver(() => {}), ob = (x) => err(() => o.observe(document.body, x)); [ob({}), ob({ attributeOldValue: false }), ob({ attributes: false, childList: true, attributeOldValue: true }), ob({ childList: true, characterData: false, characterDataOldValue: true }), ob({ childList: true, attributes: false, attributeFilter: [] })].join() }`, "TypeError,none,TypeError,TypeError,TypeError"},
		{`{ const e = document.createElement("p"), f = document.createDocumentFragment(); e.innerHTML = "<a></a><b></b><i></i>"; f.append("1", "2"); const [a, b, i] = e.children, o = new MutationObserver(() => {}); o.observe(e, { childList: true }); o.observe(f, { childList: true });
			const said = () => o.takeRecords().map((r) => (r.target === f ? "f" : "") + "+" + r.addedNodes.length + "-" + r.removedNodes.length).join();
			const l = []; e.replaceChildren(i, a); l.push(said()); a.replaceWith(b, a); l.push(e.innerHTML); said(); a.before(i, a); l.push(e.innerHTML); said(); e.append(f); l.push(said()); e.replaceChild(a, a); l.push(said()); l.join(" ") }`, "+2-3 <i></i><b></b><a></a> <b></b><i></i><a></a> f+0-2,+2-0 +0-1,+1-0"},
		{`{ const e = document.createElement("p"); e.toggleAttribute("HIDDEN"); [e.outerHTML, err(() => e.toggleAttribute("a b"))].join() }`, "<p hidden=\"\"></p>,InvalidCharacterError"},
		{`{ const e = document.createEvent("Event"), o = [err(() => dispatchEvent(e))]; e.initEvent(""); o.push(err(() => dispatchEvent(e)), new Event("a", null).bubbles); o.join() }`, "InvalidStateError,none,false"},
		{`{ const b = document.createElement("body"); b.setAttribute("onblur", "1"); const o = typeof onblur + typeof b.onblur; b.onblur = null; o + onblur }`, "functionfunctionnull"},
	})
}
