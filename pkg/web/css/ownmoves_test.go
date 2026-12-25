package css

import "testing"

// What Chromium 162 says of the same values and animations.
func TestRotateText(t *testing.T) {
	for _, c := range [][3]string{
		{"100deg", "100deg", "100deg"}, {"1 0 0 5deg", "x 5deg", "x 5deg"}, {"0 0 2 5deg", "5deg", "5deg"}, {"5deg x", "x 5deg", "x 5deg"},
		{"z 5deg", "5deg", "5deg"}, {"0.5turn", "0.5turn", "180deg"}, {"1 1 0 10deg", "1 1 0 10deg", "1 1 0 10deg"}, {"none", "none", "none"},
	} {
		for i, computed := range []bool{false, true} {
			if got := RotateText(c[0], computed); got != c[i+1] {
				t.Errorf("%s (computed: %v) is %s, want %s", c[0], computed, got, c[i+1])
			}
		}
	}
}

func TestMixMoves(t *testing.T) {
	st := Initial()
	for _, c := range []struct {
		of           int
		a, b, middle string
	}{
		{0, "none", "10px 20%", "5px 10%"}, {0, "10px", "10px 0px 8px", "10px 0px 4px"},
		{1, "100deg", "180deg", "140deg"}, {1, "none", "30deg", "15deg"}, {1, "0 1 0 0deg", "1 0 0 450deg", "x 225deg"},
		{1, "1 1 0 90deg", "0 1 1 180deg", "0.336557 0.81252 0.475963 129.095deg"}, {1, "100deg", "1 0 0 50deg", "0.483054 0 0.875591 58.9133deg"},
		{2, "none", "3", "2"}, {2, "1 2", "3 4 5", "2 3 3"}, {2, "none", "none", "none"},
	} {
		if got := st.mixMove(c.of, c.a, c.b, 0.5); got != c.middle {
			t.Errorf("%s between %s and %s is %s, want %s", moveNames[c.of], c.a, c.b, got, c.middle)
		}
	}
}

func TestMovesStayApart(t *testing.T) {
	st := *Initial()
	st.setTransform("skewX(5deg)")
	st.setMove(1, "30deg")
	st.setMove(0, "10px")
	if want := "translate(10px) rotate(30deg) skewX(5deg)"; st.Transform != want || st.onlyTransform() != "skewX(5deg)" {
		t.Errorf("%s, and %s alone; want %s", st.Transform, st.onlyTransform(), want)
	}
	st.setTransform("none")
	if want := "translate(10px) rotate(30deg) "; st.Transform != want {
		t.Errorf("%q, want %q", st.Transform, want)
	}
}

func TestCountersText(t *testing.T) {
	var none *Counters
	c := &Counters{Reset: []CounterOp{{"a", 0}, {"B", -2}}, Add: []CounterOp{{"x", 5}}}
	for prop, want := range map[string]string{"counter-reset": "a 0 B -2", "counter-increment": "x 5", "counter-set": "none"} {
		if got := c.text(prop); got != want {
			t.Errorf("%s is %s, want %s", prop, got, want)
		}
		if got := none.text(prop); got != "none" {
			t.Errorf("without counters, %s is %s", prop, got)
		}
	}
}
