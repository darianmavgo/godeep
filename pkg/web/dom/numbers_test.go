package dom

import (
	"runtime"
	"testing"
)

func TestNumbers(t *testing.T) {
	var s Numbers
	if s.Of(nil) != 0 || s.Node(0) != nil || s.Node(1) != nil {
		t.Error("nil has a number")
	}
	a, b := &Node{Tag: "a"}, &Node{Tag: "b"}
	if s.Of(a) != 1 || s.Of(b) != 2 || s.Of(a) != 1 || s.Node(1) != a || s.Node(2) != b {
		t.Error("numbers aren't kept")
	}
	for range 5000 {
		s.Of(&Node{Tag: "gone"})
		if s.last%1000 == 0 {
			runtime.GC()
		}
	}
	if len(s.of) > 3000 || len(s.of) != len(s.node) {
		t.Errorf("%d and %d are kept", len(s.of), len(s.node))
	}
	if s.Of(a) != 1 || s.Of(&Node{}) != 5003 {
		t.Error("a number changed, or was given again")
	}
	runtime.KeepAlive(a)
	runtime.KeepAlive(b)
}
