package css

import "testing"

func TestGridLineAndSpaces(t *testing.T) {
	for in, want := range map[string]string{"5 span": "span 5", "span 1 two": "span two", "-A0 33": "33 -A0", "AuTo": "auto", "3": "3", "span 2": "span 2"} {
		if got := GridLine(in); got != want {
			t.Errorf("GridLine(%q) = %q, want %q", in, got, want)
		}
	}
	for _, v := range []string{"normal", "nowrap", "pre", "pre-wrap", "pre-line"} {
		if got := spaceName(spaceParts(v)); got != v {
			t.Errorf("white-space %s is put together as %s", v, got)
		}
	}
	for v, want := range map[string][2]string{"preserve nowrap": {"preserve", "nowrap"}, "break-spaces": {"break-spaces", "wrap"}, "wrap collapse": {"collapse", "wrap"}} {
		if how, wrap := spaceParts(v); how != want[0] || wrap != want[1] {
			t.Errorf("spaceParts(%q) = %s, %s", v, how, wrap)
		}
	}
	if a, b := fromSides("right 10px, left", true), "right 10px top, left"; a != b {
		t.Errorf("fromSides = %q, want %q", a, b)
	}
}
