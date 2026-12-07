package kernel

import "testing"

func TestCompleteRunes(t *testing.T) {
	e := "é" // 2 bytes
	k := "語" // 3 bytes
	g := "😀" // 4 bytes
	for _, c := range []struct {
		in   string
		want int
	}{
		{"", 0},
		{"abc", 3},
		{"a" + e, 3},
		{"a" + e[:1], 1},
		{"a" + k[:2], 1},
		{"a" + k[:1], 1},
		{"a" + g[:3], 1},
		{"a" + g, 5},
		{"\xff\xfe", 2}, // not UTF-8: nothing to wait for
	} {
		if got := completeRunes([]byte(c.in)); got != c.want {
			t.Errorf("completeRunes(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}
