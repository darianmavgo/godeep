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
		"a--5":         "a-|-5",
		"-a":           "-|a",
		"$-5":          "$-5",
		"a?b":          "a?|b",
		"a?!":          "a?!",
		"f(x)(y)":      "f(x)|(y)",
		"a]-[b":        "a]-|[b",
		"a\u00adb-c":   "a|b-|c",
	} {
		var parts []string
		splitWord(in, lineRules{}, func(p string, _, _ bool) { parts = append(parts, p) })
		if got := strings.Join(parts, "|"); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
