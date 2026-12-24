package content

import (
	_ "embed"
	"strings"
	"testing"
)

// classes.txt has the classes that a page sees in Chromium 162: the global
// name, the class's own name, its length, the class that its prototype inherits
// from, and what a call without new says: "new" that it needs new, "-" that
// there is no constructor, "js" for those of JavaScript.
//
//go:embed testdata/classes.txt
var classesText string

func TestClassesAsChromium(t *testing.T) {
	// These still differ. Classes that are missing are missing on
	// purpose: a page would take an empty class for one that works.
	differ := map[string]bool{}
	for _, n := range strings.Fields("CSSRuleList FeaturePolicy HTMLAllCollection Highlight SnapEvent StyleSheetList") {
		differ[n] = true
	}
	p, err := LoadHTML(t.Context(), "https://example.test/", "<!doctype html><script>1</script><body>", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.EvalV8(t.Context(), `Object.getOwnPropertyNames(window).filter((k) => typeof window[k] === "function" && window[k].prototype).map((k) => {
		const C = window[k], up = Object.getPrototypeOf(C.prototype);
		let c = "js";
		try { C(); } catch (e) {
			c = /Please use/.test(e.message) ? "new" : /Illegal constructor/.test(e.message) ? "-" : "js";
		}
		return [k, C.name, C.length, up ? up.constructor.name : "-", c].join(" ");
	}).join("\n")`)
	if err != nil {
		t.Fatal(err)
	}
	ours := map[string]string{}
	for l := range strings.Lines(got) {
		l = strings.TrimSpace(l)
		n, _, _ := strings.Cut(l, " ")
		ours[n] = l
	}
	missing, total := 0, 0
	for l := range strings.Lines(classesText) {
		l = strings.TrimSpace(l)
		n, _, _ := strings.Cut(l, " ")
		total++
		switch g, ok := ours[n]; {
		case !ok:
			missing++
		case g != l && !differ[n]:
			t.Errorf("%s, in Chromium %s", g, l)
		case g == l && differ[n]:
			t.Errorf("%s is as in Chromium now", n)
		}
	}
	if missing > 22 {
		t.Errorf("%d of %d classes are missing", missing, total)
	}
}
