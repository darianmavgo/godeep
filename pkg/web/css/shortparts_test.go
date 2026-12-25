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

// Where text runs to the left, the start of a line is on the right, and a
// declaration for a side by its name only competes with the one that is there.
func TestStartInRightToLeft(t *testing.T) {
	for _, c := range [][3]string{ // the declarations, then padding-left and padding-right
		{"padding-inline-start: 40px; padding-left: 5px", "5px", "40px"},
		{"padding-left: 5px; padding-inline-start: 40px", "5px", "40px"},
		{"padding-left: 5px; padding-right: 6px; padding-inline-start: 40px", "5px", "40px"},
		{"padding-inline-start: 40px; padding-right: 6px", "0px", "6px"},
		{"padding-inline: 1px 2px", "2px", "1px"},
		{"padding-left: 1px; padding-inline-start: 2px; padding-left: 3px; padding-inline-end: 4px", "4px", "2px"},
	} {
		st := styleOf(t, "direction: rtl; "+c[0])
		if l, r := st.Computed("padding-left", nil), st.Computed("padding-right", nil); l != c[1] || r != c[2] {
			t.Errorf("%s: %s on the left and %s on the right, want %s and %s", c[0], l, r, c[1], c[2])
		}
	}
}
