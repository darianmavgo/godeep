//go:build !godeep

package hosted

import "testing"

func TestGoOutsideAddr(t *testing.T) {
	tests := []struct {
		env  string
		want string
	}{
		{"", "127.0.0.1:5640"},
		{"   ", "127.0.0.1:5640"},
		{"100.118.30.16", "100.118.30.16:5640"},
		{"100.118.30.16:5640", "100.118.30.16:5640"},
		{":5640", ":5640"},
	}
	for _, tc := range tests {
		t.Setenv("GOOUTSIDE_ADDR", tc.env)
		if got := goOutsideAddr(); got != tc.want {
			t.Errorf("GOOUTSIDE_ADDR=%q: got %q, want %q", tc.env, got, tc.want)
		}
	}
}
