package content

import (
	"testing"
)

// Scripts use the document in an iframe of their own origin, and it theirs.
func TestFrameBridge(t *testing.T) {
	p := loadHTML(t, `<!doctype html><title>outer</title><body><p id=o>out</p>
<iframe id=f width=300 height=150 srcdoc="<!doctype html><title>inner</title><body><p id=i>in</p><iframe srcdoc='x'></iframe>
<script>window.n = 5; window.list = [1, 2]; function add(a, b) { return a + b } window.hits = [];
addEventListener('message', (e) => hits.push(e.data + (e.source === parent)));
document.getElementById('i').addEventListener('click', (e) => hits.push(e.type + e.target.id));
window.up = () => parent.document.title + parent.document.getElementById('o').textContent + (frameElement === parent.document.getElementById('f'));
</script>"></iframe></body>`)
	for _, c := range [][2]string{
		{`globalThis.f = document.getElementById("f"); globalThis.w = f.contentWindow; globalThis.d = f.contentDocument; d.title + d.getElementById("i").textContent`, "innerin"},
		{`"" + (w.document === d) + (d.defaultView === w) + (w.parent === window) + (w.top === window) + (w.frameElement === f) + (window[0] === w) + (w.self === w) + (w.window === w)`, "truetruetruetruetruetruetruetrue"},
		{`w.n + w.list.length + w.add(2, 3) + w.length`, "13"},
		{`w.up()`, "outerouttrue"},
		{`d.body instanceof w.HTMLElement`, "true"},
		{`d.querySelectorAll("p").length + [...d.querySelectorAll("p")].map((e) => e.id).join() + (d.body.scrollHeight > 0)`, "1itrue"},
		{`getComputedStyle(d.body).display + w.getComputedStyle(d.getElementById("i")).display`, "blockblock"},
		{`d.getElementById("i").click(); w.hits.join()`, "clicki"},
		{`d.getElementById("i").dispatchEvent(new MouseEvent("click", { bubbles: true })); w.hits.length`, "2"},
		{`globalThis.seen = []; d.addEventListener("click", (e) => seen.push(e.target.id + (e.currentTarget === d))); d.getElementById("i").click(); seen.join()`, "itrue"},
		{`globalThis.e = document.createElement("b"); e.textContent = "new"; e.id = "n"; e.onclick = function () { seen.push(this.id) }; d.body.appendChild(e); d.getElementById("n").textContent + d.body.querySelectorAll("b").length`, "new1"},
		{`(e.parentNode === d.body) + "" + (e.ownerDocument === d) + (d.getElementById("n") === e) + (document.getElementById("n") === null)`, "truetruetruetrue"},
		{`d.getElementById("n").click(); seen.at(-1)`, "ntrue"},
		{`seen.includes("n")`, "true"},
		{`e.textContent = "later"; d.body.textContent.includes("later")`, "true"},
		{`d.body.innerHTML = "<i>all</i>"; d.body.firstChild.tagName + d.body.childNodes.length`, "I1"},
	} {
		got, err := p.EvalV8(t.Context(), c[0])
		if err != nil {
			t.Errorf("%s: %v", c[0], err)
		} else if got != c[1] {
			t.Errorf("%s: %s, want %s", c[0], got, c[1])
		}
	}
	// A window that a script has kept is still there when the frame is not.
	if got, err := p.EvalV8(t.Context(), `f.remove(); typeof w + (f.contentWindow === null)`); err != nil || got != "objecttrue" {
		t.Errorf("after remove: %s, %v", got, err)
	}
}

// An iframe without an address has a page that scripts can fill.
func TestBlankFrame(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><iframe id=f width=300 height=150></iframe></body>`)
	for _, c := range [][2]string{
		{`globalThis.f = document.getElementById("f"); globalThis.d = f.contentDocument; d.body.innerHTML = "<p id=x>hello</p>"; d.getElementById("x").offsetHeight > 0`, "true"},
		{`d.readyState + d.URL + (f.contentWindow.document === d) + (d.defaultView.frameElement === f)`, "completeabout:blanktruetrue"},
		{`const s = d.createElement("script"); s.textContent = "window.ran = 7"; d.body.appendChild(s); f.contentWindow.ran`, "7"},
		{`const q = document.createElement("script"); q.textContent = "window.ran = 8"; d.body.appendChild(q); f.contentWindow.ran + typeof window.ran`, "8undefined"},
	} {
		got, err := p.EvalV8(t.Context(), c[0])
		if err != nil {
			t.Errorf("%s: %v", c[0], err)
		} else if got != c[1] {
			t.Errorf("%s: %s, want %s", c[0], got, c[1])
		}
	}
}

// What is in a frame of another origin, or in a sandbox, is not for scripts.
func TestFrameBridgeSandbox(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><iframe id=f width=300 height=150 sandbox="allow-scripts" srcdoc="<p id=i>in</p>"></iframe></body>`)
	got, err := p.EvalV8(t.Context(), `const f = document.getElementById("f"); let r = String(f.contentDocument); try { r += f.contentWindow.document.getElementById("i") } catch (e) { r += e.name } r`)
	if err != nil || got != "nullSecurityError" {
		t.Errorf("%s, %v", got, err)
	}
}
