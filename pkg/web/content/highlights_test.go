package content

import "testing"

// CSS.highlights is where scripts name ranges for ::highlight(). The texts are those of Chromium 162.
func TestHighlightRegistry(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://a.test/", `<p id=p>text</p><script>
		const why = (fn) => { try { return String(fn()); } catch (e) { return e.name + ": " + e.message; } };
		const h = new Highlight(document.createRange());
		said = [
			CSS.highlights === CSS.highlights, CSS.highlights instanceof HighlightRegistry, CSS.highlights.set("a", h) === CSS.highlights, CSS.highlights.size, CSS.highlights.get("a") === h, [...CSS.highlights.keys()],
			CSS.highlights.delete("a"), CSS.highlights.size, Object.prototype.toString.call(CSS.highlights),
			why(() => CSS.highlights.set("a", {})), why(() => CSS.highlights.set("a")), why(() => new HighlightRegistry()),
		].join("\n");
	</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.EvalV8(t.Context(), "said")
	if want := `true
true
true
1
true
a
true
0
[object HighlightRegistry]
TypeError: Failed to execute 'set' on 'HighlightRegistry': parameter 2 is not of type 'Highlight'.
TypeError: Failed to execute 'set' on 'HighlightRegistry': 2 arguments required, but only 1 present.
TypeError: Failed to construct 'HighlightRegistry': Illegal constructor`; err != nil || got != want {
		t.Errorf("%v\n%s", err, got)
	}
}
