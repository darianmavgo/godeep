package v8

import (
	"context"
	"testing"
)

func TestIteratorZip(t *testing.T) {
	for _, c := range [][2]string{
		{`[...Iterator.zip([[1, 2, 3], ["a", "b"]])].join("|")`, "1,a|2,b"},
		{`[...Iterator.zip([[1, 2, 3], ["a"]], {mode: "longest", padding: [0, "-"]})].join("|")`, "1,a|2,-|3,-"},
		{`try { [...Iterator.zip([[1, 2], [3]], {mode: "strict"})] } catch (e) { e.name }`, "TypeError"},
		{`[...Iterator.zip([])].length`, "0"},
		{`JSON.stringify([...Iterator.zipKeyed({a: [1, 2], b: undefined, c: "x".split("")})])`, `[{"a":1,"c":"x"}]`},
		{`let log = []; const it = n => ({next() { return {value: n, done: false} }, return() { log.push(n); return {} }});
		  const z = Iterator.zip([it(1), it(2)]); z.next(); z.return(); log.join()`, "2,1"},
	} {
		v, err := NewIsolate(DefaultTierConfig()).Eval(context.Background(), c[0])
		if err != nil || v.ToString() != c[1] {
			t.Errorf("%s = %v, %v; want %s", c[0], v, err, c[1])
		}
	}
}
