package v8

import "testing"

func BenchmarkForIn(b *testing.B) {
	iso := NewIsolate(DefaultTierConfig())
	src := `var o = {childNodes: 1, textContent: 2, className: 3, parentElement: 4, attributes: 5}, n = 0;
for (var i = 0; i < 10000; i++) for (var k in o) if (o[k] === 3) n++; n`
	b.ReportAllocs()
	for b.Loop() {
		if _, err := iso.EvalNamed(b.Context(), src, "f.js"); err != nil {
			b.Fatal(err)
		}
	}
}
