package css

import "testing"

func TestMixText(t *testing.T) {
	for _, c := range []struct {
		a, b  string
		k     float64
		whole bool
		want  string // "" if there is no way between them
	}{
		{"0", "10px", 0.5, false, "5px"},
		{"1em 0%", "36px 10%", 0.5, false, "26px 5%"},
		{"10px", "50%", 0.5, false, "calc(5px + 25%)"},
		{"-4px", "4px", 0.25, false, "-2px"},
		{"1", "4", 0.5, true, "3"},
		{"90deg", "0.5turn", 0.5, false, "135deg"},
		{"circle(10% at 0px 0px)", "circle(20% at 10px 0px)", 0.5, false, "circle(15% at 5px 0px)"},
		{"red", "#0000ff", 0.5, false, "rgb(128, 0, 128)"},
		{"a1 2px", "a1 4px", 0.5, false, "a1 3px"},
		{"a1", "a2", 0.5, false, ""},
		{"auto", "1px", 0.5, false, ""},
		{"1px", "1px 2px", 0.5, false, ""},
		{`"1" 2`, `"1" 4`, 0.5, false, `"1" 3`},
		{"", "1px", 0.5, false, ""},
	} {
		if got, ok := mixText(c.a, c.b, c.k, 16, c.whole, false); got != c.want || ok != (c.want != "") {
			t.Errorf("%q to %q at %g is %q, %v, want %q", c.a, c.b, c.k, got, ok, c.want)
		}
	}
	for _, c := range [][3]string{{"1px", "2px", "3px"}, {"0", "2px", "2px"}, {"1px", "2%", "calc(1px + 2%)"}, {"auto", "2px", "2px"}, {"1", "2", "3"}} {
		if got := addText(c[0], c[1]); got != c[2] {
			t.Errorf("%q and %q are %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
