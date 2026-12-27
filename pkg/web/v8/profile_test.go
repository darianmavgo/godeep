package v8

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/v8/value"
)

// The tree has the places that Chromium 162 gives for the same functions: a function
// begins at its parenthesis, an arrow function where it is written.
func TestProfile(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	p := NewProfile()
	iso.SetGlobal("look", value.FromNative(func(context.Context, V, []V) (V, error) {
		p.Take(iso)
		return V{}, nil
	}))
	p.Rest(time.Now(), false)
	_, err := iso.EvalNamed(t.Context(), `function spin(n) { for (let i = 0; i < n; i++)
  look();
  look() }
function outer(n) { return spin(n) }
var o = { m() { return outer(3) } };
outer(200); o.m(); [1].map((x) => spin(1)); look();
`, "a.js")
	if err != nil {
		t.Fatal(err)
	}
	p.Rest(time.Now(), true)
	nodes, samples := p.Tree()
	var out strings.Builder
	var show func(id, deep int)
	show = func(id, deep int) {
		n := nodes[id-1]
		fmt.Fprintf(&out, "%s%s %d:%d hits %d %v\n", strings.Repeat(" ", deep), n.Function, n.Line, n.Column, n.Hits, n.Lines)
		for _, k := range n.Children {
			if nodes[k-1].Parent != id {
				t.Errorf("node %d has parent %d, not %d", k, nodes[k-1].Parent, id)
			}
			show(k, deep+1)
		}
	}
	show(1, 0)
	want := `(root) -1:-1 hits 0 []
 (program) -1:-1 hits 1 []
 (idle) -1:-1 hits 1 []
  0:0 hits 1 [[6 1]]
  outer 3:14 hits 0 []
   spin 0:13 hits 201 [[2 200] [3 1]]
  m 4:11 hits 0 []
   outer 3:14 hits 0 []
    spin 0:13 hits 4 [[2 3] [3 1]]
   5:27 hits 0 []
   spin 0:13 hits 2 [[2 1] [3 1]]
`
	if out.String() != want {
		t.Errorf("got\n%swant\n%s", out.String(), want)
	}
	if len(samples) != 210 || samples[0].Node != 3 || samples[209].Node != 2 {
		t.Errorf("%d samples: %v", len(samples), samples)
	}
	for i := range samples[1:] {
		if samples[i+1].At < samples[i].At {
			t.Fatalf("sample %d is before the one before it", i+1)
		}
	}
}
