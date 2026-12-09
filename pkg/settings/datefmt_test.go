package settings

import (
	"testing"
	"time"
)

func TestFormatTimeLayout(t *testing.T) {
	sample := time.Date(2026, 12, 9, 15, 40, 5, 0, time.UTC)
	cases := []struct {
		pattern string
		layout  string
		want    string
	}{
		{"", "", ""},
		{"   ", "", ""},
		{"yyyy-MM-dd hh:mm", "2006-01-02 03:04", "2026-12-09 03:40"},
		{"yyyy-MM-dd HH:mm", "2006-01-02 15:04", "2026-12-09 15:40"},
		{"yyyy-MM-dd hh:mm tt", "2006-01-02 03:04 PM", "2026-12-09 03:40 PM"},
		{"Mon 15:04", "Mon 15:04", "Wed 15:40"},
		{"2006-01-02 15:04", "2006-01-02 15:04", "2026-12-09 15:40"},
	}
	for _, tc := range cases {
		gotLayout := FormatTimeLayout(tc.pattern)
		if gotLayout != tc.layout {
			t.Errorf("FormatTimeLayout(%q) = %q, want %q", tc.pattern, gotLayout, tc.layout)
			continue
		}
		if gotLayout != "" {
			if formatted := sample.Format(gotLayout); formatted != tc.want {
				t.Errorf("%s formatted = %q, want %q", tc.pattern, formatted, tc.want)
			}
		}
	}
}
