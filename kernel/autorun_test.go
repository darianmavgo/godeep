package kernel

import (
	"slices"
	"testing"
)

func TestNativeAutorunSkipsBootSelftest(t *testing.T) {
	for _, chain := range NativeAutorun {
		if slices.Contains(chain, "selftest") {
			t.Fatalf("NativeAutorun must not run selftest on default boot: %v", NativeAutorun)
		}
	}
	found := false
	for _, chain := range NativeSelftestAutorun {
		if slices.Contains(chain, "selftest") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("NativeSelftestAutorun should retain selftest for opt-in godeep.selftest boots")
	}
}
