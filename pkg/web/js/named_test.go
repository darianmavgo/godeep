package js_test

import (
	"context"
	"testing"

	"godeep/pkg/web/content"
)

// Elements with an id are globals (HTML, named access on the Window object).
func TestNamedElements(t *testing.T) {
	p, err := content.LoadHTMLWithOptions(context.Background(), "https://example.test/", `<!doctype html><body>
		<canvas id=c></canvas><p id="two words"></p><form name=login></form><p name=notme></p>
		<b id=twice></b><b id=twice></b><p id=shadowed></p><p id=addEventListener></p>
		<script>window.atParse = [typeof c.getContext, typeof later]; var shadowed = 5; window.out = [];
		try { nothing } catch (e) { out.push(e.message) }</script><div id=later></div></body>`,
		content.Options{ViewportWidth: 300, ViewportHeight: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var got []any
	evalTo(t, p, `
		const tag = (e) => e && e.tagName;
		out.push(atParse[0], tag(c), tag(window.c), tag(window["two words"]), tag(login), typeof notme, "notme" in window, twice.length);
		out.push(shadowed, typeof addEventListener, Object.hasOwn(window, "c"), "c" in window, typeof later);
		const d = document.createElement("i"); d.id = "made";
		out.push(typeof made); document.body.append(d); out.push(tag(made)); d.remove(); out.push(typeof made);
		document.body.insertAdjacentHTML("beforeend", "<u id=inner></u>"); out.push(tag(inner));
		inner = 3; out.push(inner, window.inner);
		c = 1; out.push(c); delete window.c; out.push(tag(c));
		return out`, &got)
	want := []any{"nothing is not defined", "function", "CANVAS", "CANVAS", "P", "FORM", "undefined", false, 2.0,
		5.0, "function", false, true, "object", "undefined", "I", "undefined", "U", 3.0, 3.0, 1.0, "CANVAS"}
	for i := range max(len(got), len(want)) {
		if i >= len(got) || i >= len(want) || got[i] != want[i] {
			t.Fatalf("at %d:\n got %v\nwant %v", i, got, want)
		}
	}
}
