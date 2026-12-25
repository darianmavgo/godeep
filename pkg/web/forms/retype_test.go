package forms

import "testing"

func TestRetype(t *testing.T) {
	for _, c := range []struct {
		attrs, typed string // typed: what a script gave it, if anything
		to           string
		want         string
		caret        bool
	}{
		{"type=text value=a", "b", "hidden", "b", false},   // the markup takes it
		{"type=text value=a", "", "checkbox", "a", false},  // as it was
		{"type=hidden value=a", "", "text", "a", true},     // the markup again
		{"type=text value=abc", "x1", "number", "", false}, // cleaned
		{"type=text", "12", "number", "12", false},
		{"type=number value=5", "7", "text", "7", true},
		{"type=text value=a", "b", "search", "b", false}, // both can be selected
		{"type=text value=a", "", "nonsense", "a", false},
	} {
		n := input(t, c.attrs)
		if c.typed != "" {
			n.SetLive("value", c.typed, true)
		}
		caret := Retype(n, c.to, true)
		if got := n.Get("value"); got != c.want || caret != c.caret {
			t.Errorf("%s with %q to %s: %q, caret %v; want %q, %v", c.attrs, c.typed, c.to, got, caret, c.want, c.caret)
		}
	}
	n := input(t, "type=number value=1")
	Retype(n, "", false)
	if Type(n) != "text" {
		t.Errorf("without a type it is %s", Type(n))
	}
}
