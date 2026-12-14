package dtb

import (
	"slices"
	"strings"
	"testing"

	"godeep/kernel/fdt"
)

func TestJ316sCleanFDT(t *testing.T) {
	if len(J316s) < 40 {
		t.Fatalf("J316s too short: %d bytes", len(J316s))
	}
	root, err := fdt.Parse(J316s)
	if err != nil {
		t.Fatalf("fdt.Parse(J316s): %v", err)
	}
	compat := root.Strings("compatible")
	if !slices.Contains(compat, "apple,j316s") {
		t.Fatalf("root compatible = %q, want apple,j316s", compat)
	}
	// Must be a clean base DTB without pre-baked m1n1 /chosen fixups.
	if ch := root.Find("/chosen"); ch != nil {
		for k := range ch.Props {
			if strings.HasPrefix(k, "asahi,m1n1-") {
				t.Fatalf("J316s has pre-baked m1n1 property /chosen/%s", k)
			}
		}
	}
	got, ok := ForCompat("apple,j316s")
	if !ok || len(got) != len(J316s) {
		t.Fatalf("ForCompat(apple,j316s) = (%d bytes, %v)", len(got), ok)
	}
	if _, ok := ForCompat("apple,unknown"); ok {
		t.Fatal("ForCompat accepted unknown board")
	}
}
