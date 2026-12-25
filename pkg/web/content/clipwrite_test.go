package content

import (
	"strings"
	"testing"
	"time"
)

// navigator.clipboard and ClipboardItem as Chromium 162 has them, where the text
// goes to Options.OnCopy.
func TestClipboardItem(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://a.example/", `<!doctype html><button id=b>x</button>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var got string
	p.onCopy = func(s string) { got = s }
	for _, c := range []struct{ js, want, copied string }{
		{`(() => { const c = new ClipboardItem({"text/plain": "a", "text/html": new Blob(["b"])}); return JSON.stringify([c.types, Object.isFrozen(c.types), c.types === c.types, Object.keys(c), String(c)]); })()`,
			`[["text/plain","text/html"],true,true,[],"[object ClipboardItem]"]`, ""},
		{`(() => { try { new ClipboardItem({}); } catch (e) { return String(e); } })()`, "TypeError: Failed to construct 'ClipboardItem': Empty dictionary argument", ""},
		{`["text/plain", "text/html", "image/png", "image/svg+xml", "image/jpeg", "web text/x", "TEXT/plain", ""].map((t) => +ClipboardItem.supports(t)).join("")`, "11110100", ""},
		{`await new ClipboardItem({"text/plain": Promise.resolve("a")}).getType("text/plain").then(async (b) => b.type + await b.text())`, "text/plaina", ""},
		{`await new ClipboardItem({"text/plain": "a"}).getType("x/y").catch((e) => String(e))`, "NotFoundError: Failed to execute 'getType' on 'ClipboardItem': The type was not found", ""},
		{`await navigator.clipboard.write([new ClipboardItem({"text/plain": new Blob(["of a blob"], {type: "text/plain"}), "text/html": "<b>"})]).then(String)`, "undefined", "of a blob"},
		{`await navigator.clipboard.write([new ClipboardItem({"text/plain": Promise.resolve("later")})]).then(String)`, "undefined", "later"},
		{`await navigator.clipboard.write([{}]).catch((e) => String(e))`, "TypeError: Failed to execute 'write' on 'Clipboard': Failed to convert value to 'ClipboardItem'.", ""},
		{`await navigator.clipboard.write([new ClipboardItem({"image/jpeg": "a"})]).catch((e) => e.name)`, "NotAllowedError", ""},
		{`await navigator.clipboard.writeText("a text").then(String)`, "undefined", "a text"},
	} {
		got = ""
		js := c.js
		if later, ok := strings.CutPrefix(js, "await "); ok {
			if _, err := p.EvalV8(t.Context(), "self.r = undefined; "+later+".then((v) => { r = v; }); 0"); err != nil {
				t.Error(err)
			}
			for range 20 {
				time.Sleep(2 * time.Millisecond)
				p.Tick()
			}
			js = "r"
		}
		s, err := p.EvalV8(t.Context(), js)
		if s != c.want || got != c.copied || err != nil {
			t.Errorf("%s\n is %q %v, want %q; copied %q, want %q", c.js, s, err, c.want, got, c.copied)
		}
	}
}
