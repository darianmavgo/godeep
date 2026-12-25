package layout

import "testing"

func TestEdges(t *testing.T) {
	lines := gridLinesOf(2, []lineName{{"mid", 1}}, nil, false)
	at, size := []float64{0, 220}, []float64{200, 300} // a gap of 20
	for _, c := range []struct {
		from, to string
		a, z     float64
	}{
		{"", "", -5, 600},
		{"1", "2", 0, 200},
		{"2", "3", 220, 520},
		{"auto", "2", -5, 200},
		{"2", "auto", 220, 600},
		{"3", "1", 0, 520},
		{"2", "2", 220, 600},
		{"1", "span 2", 0, 520},
		{"span 1", "3", 220, 520},
		{"span 2", "auto", -5, 600},
		{"mid", "-1", 220, 520},
		{"7", "9", -5, 600},
	} {
		if a, z := edges(lines, c.from, c.to, at, size, -5, 600); a != c.a || z != c.z {
			t.Errorf("%q to %q: %g to %g, want %g to %g", c.from, c.to, a, z, c.a, c.z)
		}
	}
}
