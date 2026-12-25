package html

import "testing"

func TestInstruction(t *testing.T) {
	for _, c := range []struct {
		text, target, data string
		open               bool
	}{
		{"?a b?", "a", "b", false}, {"?a", "a", "", false}, {"?a?", "a", "", false}, {"?a  b ? c??", "a", "b ? c?", false},
		{"?a-1_ x", "a-1_", "x", false}, {"?1a b", "", "?1a b", false}, {"?a=b", "", "?a=b", false}, {"?", "", "?", false},
		{"?xml version?", "", "?xml version?", false}, {"?XML-stylesheet x", "", "?XML-stylesheet x", false},
		{"?a", "?", "", true}, {"?a b", "a", "b", true}, {"?1", "", "?1", true},
	} {
		if target, data := instruction(c.text, c.open); target != c.target || data != c.data {
			t.Errorf("%q: %q, %q", c.text, target, data)
		}
	}
}
