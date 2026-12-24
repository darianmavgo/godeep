package css

import "testing"

func TestMediaQueriesLevel4RangeSyntax(t *testing.T) {
	cases := []struct {
		query string
		want  bool
	}{
		{"(width >= 1012px)", true},
		{"(width < 1012px)", false},
		{"(width <= 767px)", false},
		{"(width > 1000px)", true},
		{"(width >= 48rem)", true},
		{"(width < 48rem)", false},
		{"(48rem <= width < 100rem)", true},
		{"(48rem <= width < 64rem)", false},
		{"(height <= 800px)", true},
		{"(height < 600px)", false},
		{"screen and (width >= 64rem)", true},
		{"screen and (width < 40rem)", false},
	}
	for _, tc := range cases {
		if got := EvalMediaFor(tc.query, DefaultViewportW, DefaultViewportH, false); got != tc.want {
			t.Errorf("EvalMediaFor(%q) = %v, want %v", tc.query, got, tc.want)
		}
	}
}
