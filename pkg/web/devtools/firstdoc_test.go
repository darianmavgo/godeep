package devtools

import "testing"

// A frame has an empty document until its own arrives, and is known by the script that
// made it.
func TestFirstDocument(t *testing.T) {
	look := `Runtime.evaluate {"expression":"[...document.querySelectorAll('iframe')].map(f => { const d = f.contentDocument, w = f.contentWindow; return !d ? 'none' : [d.URL, d.readyState, d.compatMode, d.documentElement.outerHTML, w.location.href, d.defaultView === w].join(' ') }).join('; ') + (window.first ? [first === document.querySelector('iframe').contentDocument, first.URL, first.defaultView] : '')","returnByValue":true}`
	like(t, "firstdoc", map[string]string{"/": `<!doctype html><title>One</title><p>Text</p><div id=d></div><script>
function one(more) { const f = document.createElement("iframe"); Object.assign(f, more); document.body.append(f); return f; }
function two() { window.first = one({ src: "/slow", name: "a" }).contentDocument; }
function three() { one({ src: "/slow3", sandbox: "allow-scripts", id: "b" }); }
function four() { d.innerHTML = "<iframe></iframe><iframe srcdoc=x></iframe>"; }
async function five() { await 1; one({ src: "/written" }); }
</script>`, "/slow": `<!doctype html><title>Two</title><p>Late</p>`, "/slow3": `<!doctype html><title>Three</title>`, "/in4": `4`, "/written": `<p>One</p><script>document.write("<iframe src=/in4></iframe>")</script><iframe></iframe>`},
		`run 0`, `Page.enable`,
		`begin setTimeout(two)`, look, `Page.getFrameTree`, `late`, look, `Page.getFrameTree`,
		`begin setTimeout(four)`, `late`,
		`begin setTimeout(five)`, `late`, `Page.getFrameTree`,
		`begin setTimeout(three)`, look, `Page.getFrameTree`,
	)
}
