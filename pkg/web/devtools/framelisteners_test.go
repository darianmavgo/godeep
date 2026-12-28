package devtools

import "testing"

// A listener is of the page that its element is in, whichever page's script added it.
func TestListenersAcrossFrames(t *testing.T) {
	like(t, "framelisteners", map[string]string{"/": `<!DOCTYPE html><iframe id=f src="/in"></iframe><p id=p>p</p><script>
onload = () => {
	const d = f.contentDocument, b = d.getElementById("b")
	b.addEventListener("hover", () => {}, {capture: true, once: true})
	d.body.addEventListener("wheel", () => {}, {passive: true})
	f.contentWindow.addEventListener("message", () => {})
	f.contentWindow.hear(document.getElementById("p"))
	document.getElementById("p").addEventListener("click", () => {})
}</script>`, "/in": `<!DOCTYPE html><button id=b>b</button><script>b.addEventListener("click", () => {}); function hear(p) { p.addEventListener("keydown", () => {}) }</script>`},
		"run 0",
		"LISTENERS document.getElementById('p')",
		"LISTENERS f.contentDocument.getElementById('b')",
		`LISTENERS f.contentDocument.getElementById('b') {"pierce":true}`,
		"LISTENERS f.contentWindow",
		`DOM.enable {}`, `DOM.getDocument {"depth": -1, "pierce": true}`,
		"HEARD 5", "HEARD 6", "HEARD 7", "HEARD 10", "HEARD 11")
}
