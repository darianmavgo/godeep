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

func TestHostedGoOutsideIsDefault(t *testing.T) {
	tests := []struct {
		gooutsideEnv       string
		godeepGooutsideEnv string
		want               bool
	}{
		{"", "", true},
		{"   ", "", true},
		{"127.0.0.1:5640", "", false},
		{"", "127.0.0.1:5640", false},
		{"   ", "127.0.0.1:0", false},
	}
	for _, tc := range tests {
		t.Setenv("GOOUTSIDE_ADDR", tc.gooutsideEnv)
		t.Setenv("GODEEP_GOOUTSIDE_ADDR", tc.godeepGooutsideEnv)
		if got := hostedGoOutsideIsDefault(); got != tc.want {
			t.Errorf("GOOUTSIDE_ADDR=%q GODEEP_GOOUTSIDE_ADDR=%q: got %v, want %v",
				tc.gooutsideEnv, tc.godeepGooutsideEnv, got, tc.want)
		}
	}
}
