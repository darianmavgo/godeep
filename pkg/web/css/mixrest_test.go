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
		{"10px", "50%", 0.5, false, "calc(25% + 5px)"},
		{"calc(10px + 5%)", "16px", 0.25, false, "calc(3.75% + 11.5px)"},
		{"100%", "calc(50% - 20px)", 0.5, false, "calc(75% - 10px)"},
		{"0px", "50%", 0.5, false, "25%"},
		{"inset(0px 100%)", "inset(4px)", 0.5, false, ""},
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
		if got := addText(c[0], c[1], 16); got != c[2] {
			t.Errorf("%q and %q are %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestAllSides(t *testing.T) {
	for _, c := range [][3]string{
		{"clip-path", "inset(0px)", "inset(0px 0px 0px 0px round 0px 0px 0px 0px / 0px 0px 0px 0px)"}, {"clip-path", "inset(1px 2px)", "inset(1px 2px 1px 2px round 0px 0px 0px 0px / 0px 0px 0px 0px)"},
		{"clip-path", "inset(1px 2px 3px)", "inset(1px 2px 3px 2px round 0px 0px 0px 0px / 0px 0px 0px 0px)"}, {"clip-path", "inset(1px round 4px)", "inset(1px 1px 1px 1px round 4px 4px 4px 4px / 4px 4px 4px 4px)"},
		{"clip-path", "circle(5px)", "circle(5px)"}, {"border-spacing", "4px", "4px 4px"}, {"border-spacing", "0px 8px", "0px 8px"}, {"zoom", "1", "1"},
	} {
		if got := allSides(c[0], c[1]); got != c[2] {
			t.Errorf("%s: %s is %s, want %s", c[0], c[1], got, c[2])
		}
	}
}

func TestFewSides(t *testing.T) {
	for in, want := range map[string]string{
		"inset(0px 0px 0px 0px)": "inset(0px)", "inset(1px 2px 1px 2px)": "inset(1px 2px)", "inset(1px 2px 3px 2px)": "inset(1px 2px 3px)",
		"inset(1px 2px 1px 3px)": "inset(1px 2px 1px 3px)", "inset(1px 1px 1px 1px round 4px)": "inset(1px round 4px)", "circle(5px)": "circle(5px)",
	} {
		if got := ShapeText("clip-path", in, true); got != want {
			t.Errorf("%s is %s, want %s", in, got, want)
		}
	}
}

func TestMixTracks(t *testing.T) {
	for _, c := range [][3]string{
		{"0fr", "1fr", "0.25fr"}, {"minmax(0px, 1fr) 100px", "minmax(0px, 1fr) 200px", "minmax(0px, 1fr) 125px"},
		{"repeat(2, 1fr)", "repeat(3, 1fr)", ""}, {"1fr", "1fr 1fr", ""}, {"none", "1fr", ""}, {"repeat(2, 10px)", "repeat(2, 20px)", "repeat(2, 12.5px)"},
	} {
		if got, _ := mixTracks(c[0], c[1], 0.25, 16); got != c[2] {
			t.Errorf("%s to %s is %s, want %s", c[0], c[1], got, c[2])
		}
	}
}

func TestSumOf(t *testing.T) {
	for in, want := range map[string]string{"calc(10px + 5%)": "calc(5% + 10px)", "calc(5% - (3px + 1%) * 2)": "calc(3% - 6px)", "calc(1px * 3)": "3px", "calc(1em + 2px)": "", "min(1px, 5%)": "", "calc(2 * 3)": ""} {
		got := ""
		if s, ok := sumOf(Length{Unit: UnitCalc, Expr: in}); ok {
			got = s.text()
		}
		if got != want {
			t.Errorf("%s is %s, want %s", in, got, want)
		}
	}
}

func TestOriginText(t *testing.T) {
	for in, want := range map[string]string{"": "50% 50%", "top": "50% 0%", "left": "0% 50%", "bottom right": "100% 100%", "10px": "10px 50%", "center 20%": "50% 20%"} {
		if got := originText(in); got != want {
			t.Errorf("%q is %s, want %s", in, got, want)
		}
	}
}

func TestRatio(t *testing.T) {
	for in, want := range map[string]float64{"3 / 2": 1.5, "2": 2, "auto": 0, "0 / 1": 0, "auto 1 / 2": 0} {
		if got, ok := ratio(in); ok != (want > 0) || ok && got != want {
			t.Errorf("%s: %v %v", in, got, ok)
		}
	}
}
