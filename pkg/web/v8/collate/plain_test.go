package collate

import (
	"math/rand/v2"
	"testing"
)

// The short way gives what the long one does.
func TestPlain(t *testing.T) {
	letters := []string{"a", "b", "A", "B", "c", "h", "l", "L", "-", " ", "1", "é", "\u0301", "\x01", "z", "'"}
	word := func() (s string) {
		for range rand.IntN(6) {
			s += letters[rand.IntN(len(letters))]
		}
		return s
	}
	for _, loc := range []string{"en_US", "es", "cs", "da", "de", "sv", "hu"} {
		o := For(loc, "")
		used := 0
		for range 20000 {
			a, b := word(), word()
			got, ok := o.plain(a, b)
			if !ok {
				continue
			}
			used++
			if want := o.compare(a, b, Options{Strength: Tertiary}); got != want && a != b && o.CaseFirst == 0 {
				t.Fatalf("%s: %q, %q: %d, want %d", loc, a, b, got, want)
			}
		}
		if used < 1000 {
			t.Errorf("%s: only %d", loc, used)
		}
	}
}
