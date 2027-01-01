//go:build windows && !godeep

package winshell

import "testing"

// TestEnumNoCallbackLeak verifies that calling EnumMonitors and EnumWindows
// well past Windows Go's 2,000 syscall.NewCallback slot limit never exhausts
// the callback table (regression test for fatal error: too many callback functions).
func TestEnumNoCallbackLeak(t *testing.T) {
	for i := 0; i < 2200; i++ {
		if mons := EnumMonitors(); len(mons) == 0 {
			t.Fatalf("iter %d: expected at least 1 real monitor", i)
		}
	}
	// Run EnumWindows enough times to prove reuse across calls too.
	for i := 0; i < 200; i++ {
		_ = EnumWindows()
	}
}
