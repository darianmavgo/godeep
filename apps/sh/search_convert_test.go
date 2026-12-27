package sh

import (
	"strings"
	"testing"
	"time"
)

func TestConvertQuery(t *testing.T) {
	now := time.Date(2026, 12, 26, 18, 0, 0, 0, time.UTC)

	cases := []struct {
		q    string
		want string
	}{
		{"100 cm to m", "1 m"},
		{"1 mi in ft", "5280 ft"},
		{"1 kg to g", "1000 g"},
		{"32 f to c", "0 °C"},
		{"100 c in f", "212 °F"},
		{"0 c to k", "273.15 K"},
		{"1 gib to mib", "1024 MiB"},
		{"3pm pst in est", "6:00 PM EST"},
		{"14:30 utc to est", "9:30 AM EST"},
		{"now in utc", "18:00 UTC"},
	}
	for _, tc := range cases {
		ans, _, ok := convertQuery(tc.q, now)
		if !ok {
			t.Errorf("%q: expected ok", tc.q)
			continue
		}
		if !strings.HasPrefix(ans, tc.want) {
			t.Errorf("%q: got %q, want %q", tc.q, ans, tc.want)
		}
	}

	// Non-conversions return false.
	for _, bad := range []string{"hello", "10 km to kg", "2 + 2", "100 foo to bar"} {
		if _, _, ok := convertQuery(bad, now); ok {
			t.Errorf("%q: expected !ok", bad)
		}
	}
}
