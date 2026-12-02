package fat

import (
	"testing"
)

func TestShortAliasDoesNotPanic(t *testing.T) {
	a, err := shortAlias("File Name.txt", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(a[:]); got != "FILENA~1TXT" {
		t.Fatalf("alias %q", got)
	}
	taken := map[string]bool{}
	for n := 1; n <= 3; n++ {
		a, err = shortAliasRange("File Name.txt", taken, 1, 3)
		if err != nil {
			t.Fatalf("alias %d: %v", n, err)
		}
		taken[string(a[:])] = true
	}
	if _, err := shortAliasRange("File Name.txt", taken, 1, 3); err == nil || err.Error() != "fat: directory full" {
		t.Fatalf("exhausted: %v", err)
	}
	// "~10000000" is 9 characters. The old code sliced the stem with a
	// negative bound and panicked.
	if _, err := shortAliasRange("a.txt", nil, 10_000_000, 10_000_000); err == nil || err.Error() != "fat: directory full" {
		t.Fatalf("long tail: %v", err)
	}
}
