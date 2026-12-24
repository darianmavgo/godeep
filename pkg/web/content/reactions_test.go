package content

import "testing"

// evalAll runs each script on p and compares what it gives.
func evalAll(t *testing.T, p *Page, cases [][2]string) {
	t.Helper()
	for _, c := range cases {
		got, err := p.EvalV8(t.Context(), c[0])
		if err != nil {
			t.Errorf("%s: %v", c[0], err)
		} else if got != c[1] {
			t.Errorf("%s:\n got %s\nwant %s", c[0], got, c[1])
		}
	}
}

// The callbacks of a custom element run when the whole change is done, all
// those of one element before those of the next, as in Chrome.
func TestElementReactions(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><div id=a><p-q><r-s></r-s></p-q></div><div id=b></div><script>
const L = [], at = (e) => e.isConnected + (e.parentNode ? e.parentNode.id || e.parentNode.nodeName : "");
for (const t of ["p-q", "r-s"]) customElements.define(t, class extends HTMLElement {
	connectedCallback() { L.push("+" + this.localName + at(this)); }
	disconnectedCallback() { L.push("-" + this.localName + at(this)); }
});
const run = (f) => { L.length = 0; f(); return L.join(" "); };
const pq = document.querySelector("p-q"), rs = document.querySelector("r-s");
</script></body>`)
	evalAll(t, p, [][2]string{
		{`run(() => b.appendChild(pq))`, "-p-qtrueb +p-qtrueb -r-strueP-Q +r-strueP-Q"},
		{`run(() => a.append(pq, "x"))`, "-p-qtruea +p-qtruea -r-strueP-Q +r-strueP-Q"},
		{`run(() => b.replaceChildren(rs, pq))`, "-r-strueb +r-strueb -p-qtrueb +p-qtrueb"},
		{`run(() => { const f = document.createDocumentFragment(); f.append(rs); L.push("|"); a.append(f) })`, "-r-sfalse#document-fragment | +r-struea"},
		{`run(() => rs.remove())`, "-r-sfalse"},
		{`customElements.define("s-t", class extends HTMLElement { connectedCallback() { L.push("+st"); this.nextSibling.remove() } });
		  customElements.define("u-v", class extends HTMLElement { connectedCallback() { L.push("+uv" + at(this)) } disconnectedCallback() { L.push("-uv") } });
		  run(() => b.append(document.createElement("s-t"), document.createElement("u-v")))`, "+st +uvfalse -uv"},
		{`b.append.name + b.replaceWith.name + b.append.length`, "appendreplaceWith0"},
	})
}

// Pictures and buttons with nothing in them stand on a line, and an inline
// element is as large as the blocks in it, also in a shadow tree.
func TestEmptyOnLine(t *testing.T) {
	p := loadHTML(t, `<!doctype html><style>body { margin: 0; font: 10px Arial }</style>
<div id=a><img></div><div id=b><img alt="" width=99></div><div id=c><button style="width:40px;height:40px"></button></div>
<div id=d><x-a><div style="height:30px"></div></x-a></div><div id=e><x-s><p style="height:20px;margin:0"></p></x-s></div>
<div id=f><button></button></div>
<script>const h = (e) => Math.round(e.getBoundingClientRect().height);
const s = document.querySelector("x-s").attachShadow({ mode: "open" }); s.innerHTML = "<x-b><slot></slot></x-b>";</script>`)
	evalAll(t, p, [][2]string{
		{`(h(a) > 9) + "" + (h(b) === h(a)) + h(b.firstChild) + b.firstChild.offsetWidth`, "truetrue099"},
		{`h(c)`, "40"},
		{`h(d.firstChild)`, "30"},
		{`h(e.firstChild) + "," + h(s.firstChild) + "," + h(s.querySelector("slot"))`, "20,20,0"},
		{`f.firstChild.getBoundingClientRect().bottom > a.getBoundingClientRect().height + f.getBoundingClientRect().top - 1`, "true"},
	})
}
