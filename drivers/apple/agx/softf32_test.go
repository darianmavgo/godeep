package agx

import (
	"math"
	"math/rand"
	"testing"
)

func TestSoftF32Exact(t *testing.T) {
	for _, c := range []struct {
		got  sf
		want float32
	}{
		{sfInt(3), 3}, {sfInt(-7), -7}, {sfInt(0), 0}, {sfInt(1000), 1000},
		{sfDivInt(4), 0.25}, {sfOf(1).sub(sfOf(0.25)), 0.75}, {sfOf(1.5).mul(sfOf(2)), 3},
		{sfOf(0.5).add(sfOf(0.25)), 0.75}, {sfInt(20).div(sfInt(1000)), 0.02},
		{sfOf(2).neg(), -2}, {sfOf(65536), 65536},
	} {
		if c.got.f32() != c.want {
			t.Errorf("got %v (%#x), want %v", c.got.f32(), uint32(c.got), c.want)
		}
	}
	if d := sfOf(1).div(sfOf(0)); !math.IsInf(float64(d.f32()), 1) {
		t.Errorf("1/0 = %v", d.f32())
	}
}

// 1 - 1/3 is an exact tie between two floats: IEEE rounds to even
// (0x3f2aaaaa), the soft float half up (0x3f2aaaab), as macOS does.
func TestSoftF32RoundsHalfUp(t *testing.T) {
	if got := sfDivInt(3).oneMinus(); uint32(got) != 0x3f2aaaab {
		t.Fatalf("1 - 1/3 = %#x, want 0x3f2aaaab", uint32(got))
	}
	third := float32(1) / 3
	if ieee := 1 - third; math.Float32bits(ieee) != 0x3f2aaaaa {
		t.Fatalf("IEEE 1 - 1/3 = %#x", math.Float32bits(ieee))
	}
}

// Elsewhere it stays within one ulp of IEEE.
func TestSoftF32NearIEEE(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	ulp := func(a, b float32) int64 {
		d := int64(math.Float32bits(a)) - int64(math.Float32bits(b))
		if d < 0 {
			d = -d
		}
		return d
	}
	for i := 0; i < 20000; i++ {
		a := float32(r.Float64()*1000 + 0.001)
		b := float32(r.Float64()*1000 + 0.001)
		for _, c := range []struct {
			name      string
			got, want float32
		}{
			{"div", sfOf(a).div(sfOf(b)).f32(), a / b},
			{"mul", sfOf(a).mul(sfOf(b)).f32(), a * b},
			{"add", sfOf(a).add(sfOf(b)).f32(), a + b},
		} {
			if ulp(c.got, c.want) > 1 {
				t.Fatalf("%s(%v, %v) = %v, IEEE %v", c.name, a, b, c.got, c.want)
			}
		}
	}
}
