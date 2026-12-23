package layout

import (
	"strings"
	"testing"
)

// Where a word can break at a hyphen, as Chrome has it.
func TestHyphenBreaks(t *testing.T) {
	for in, want := range map[string]string{
		"330-331-2003": "330-|331-|2003",
		"well-known":   "well-|known",
		"ABCD-1234":    "ABCD-|1234",
		"-5":           "-5",
		"(-5)":         "(-5)",
		"a--5":         "a--5",
	} {
		var parts []string
		splitWord(in, false, func(p string, _ bool) { parts = append(parts, p) })
		if got := strings.Join(parts, "|"); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
