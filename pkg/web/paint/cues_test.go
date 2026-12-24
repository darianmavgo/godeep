package paint

import "testing"

func TestCueTop(t *testing.T) {
	busy := func(high float64, taken ...[2]float64) func(float64) bool {
		return func(top float64) bool {
			if top < 0 || top+high > 100 {
				return false
			}
			for _, t := range taken {
				if top < t[1] && t[0] < top+high {
					return false
				}
			}
			return true
		}
	}
	for _, c := range []struct {
		line, high float64
		taken      [][2]float64
		want       float64
	}{
		{-1, 10, nil, 90},
		{-1, 20, nil, 80}, // two lines don't fit at the last one
		{-1, 10, [][2]float64{{90, 100}}, 80},
		{0, 10, [][2]float64{{0, 10}}, 10},
		{-3, 10, [][2]float64{{0, 80}}, 80},  // none above: the other way
		{2, 10, [][2]float64{{20, 100}}, 10}, // none below
		{-1, 10, [][2]float64{{0, 100}}, 90}, // none at all
		{50, 10, nil, 90},                    // from outside
		{-50, 10, nil, 0},
	} {
		if got := cueTop(c.line, 10, c.high, 100, 100, busy(c.high, c.taken...)); got != c.want {
			t.Errorf("line %v, %v high, beside %v: at %v, want %v", c.line, c.high, c.taken, got, c.want)
		}
	}
}
