package css

import "testing"

func TestAbsolutePath(t *testing.T) {
	for in, want := range map[string]string{
		"M9 1 a2 2 0 0 1 3 4h5L 2,3z": "M 9 1 A 2 2 0 0 1 12 5 H 17 L 2 3 Z",
		"m1 1v2h3zl1 1c1 2 3 4 5 6":    "M 1 1 V 3 H 4 Z L 2 2 C 3 4 5 6 7 8",
		"M0 0q1 1 2 2t3 3s1 1 2 2m1-1": "M 0 0 Q 1 1 2 2 T 5 5 S 6 6 7 7 M 8 6",
	} {
		text, ok := pathText(`"` + in + `"`)
		if got := absolutePath(text); !ok || got != `path("`+want+`")` {
			t.Errorf("%s: %s, not %s", in, got, want)
		}
	}
}
