package css

import (
	"math"
	"testing"
)

// A transform in space comes out of its parts as it went in, and halfway
// between two turns about one axis is the turn between them.
func TestMixMatrix4(t *testing.T) {
	near := func(a, b Matrix4) bool {
		for i := range a {
			if math.Abs(a[i]-b[i]) > 1e-9 {
				return false
			}
		}
		return true
	}
	skew := Matrix4{1, .3, -.2, 0, 0, 1, .5, 0, 0, 0, 1, 0, 0, 0, 0, 1}
	for _, m := range []Matrix4{
		Identity4,
		Move4(1, 2, 3),
		Perspective4(500).Mul(Move4(10, -4, 30)).Mul(rotation(1, 0, 0, .7)).Mul(rotation(0, 1, 0, -1.1)).Mul(skew),
		rotation(0, 0, 1, 2.5).Mul(Matrix4{-2, 0, 0, 0, 0, 3, 0, 0, 0, 0, .5, 0, 0, 0, 0, 1}),
	} {
		m = m.Mul(Matrix4{1 / m[15], 0, 0, 0, 0, 1 / m[15], 0, 0, 0, 0, 1 / m[15], 0, 0, 0, 0, 1 / m[15]}) // the same transform
		if got, ok := mixMatrix4(m, m, .3); !ok || !near(got, m) {
			t.Error(got, "want", m)
		}
		if got, ok := mixMatrix4(m, Identity4, 0); !ok || !near(got, m) {
			t.Error("at the start:", got, "want", m)
		}
	}
	if got, ok := mixMatrix4(rotation(1, 0, 0, .2), rotation(1, 0, 0, 1.4), .5); !ok || !near(got, rotation(1, 0, 0, .8)) {
		t.Error(got)
	}
	if _, ok := mixMatrix4(Matrix4{}, Identity4, .5); ok {
		t.Error("nothing at all has no parts")
	}
}
