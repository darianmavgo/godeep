package devtools

import (
	"encoding/json"
	"runtime"
	"testing"
)

// The preview of a large array has a hundred of its elements, and what is needed for it
// doesn't grow with the array: the names of all elements of one of 400 MB took 2.4 GB
// and ended the browser.
func TestLargeArrays(t *testing.T) {
	p := newProbe(t, "")
	for _, c := range []struct {
		make, first string
		shown       int
	}{
		{`globalThis.big = new Uint8Array(3e7)`, "0", 100},
		{`globalThis.big = new Array(2e6).fill(7)`, "0", 100},
		{`globalThis.big = new Uint8Array(100)`, "0", 105},
		{`globalThis.big = Object.assign([1, 2], {x: 1})`, "0", 3},
		{`globalThis.big = Array.from({length: 300}, (_, i) => i); for (let i = 0; i < 150; i++) Object.defineProperty(big, i, {set() {}}); big`, "150", 100},
	} {
		p.eval(c.make+"; 1", "")
		took := func(what string, f func() any) any {
			var a, b runtime.MemStats
			runtime.ReadMemStats(&a)
			v := f()
			runtime.ReadMemStats(&b)
			if mb := (b.TotalAlloc - a.TotalAlloc) >> 20; mb > 20 {
				t.Errorf("%s of %s took %d MB", what, c.make, mb)
			}
			return v
		}
		v := took("a preview", func() any {
			return p.call("Runtime.evaluate", `{"expression":"big","generatePreview":true}`)
		})
		l, _ := at(v, "result.preview.properties").([]any)
		if len(l) != c.shown || at(l[0], "name") != c.first {
			t.Errorf("%s: %d in the preview, first %v", c.make, len(l), l[:min(len(l), 1)])
		}
		took("console.log", func() any { return p.eval("console.log(big); 1", "") })
		took("what isn't indexed", func() any {
			r := p.call("Runtime.getProperties", `{"ownProperties":true,"nonIndexedPropertiesOnly":true,"objectId":`+quoted(at(v, "result.objectId").(string))+`}`)
			for _, x := range at(r, "result").([]any) {
				if n := at(x, "name"); n == "0" || n == "1" {
					b, _ := json.Marshal(x)
					t.Errorf("%s: an element among what isn't indexed: %s", c.make, b)
				}
			}
			return nil
		})
	}
}
