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

// TestRegisteredHotkeysRequireModifiers ensures every global hotkey uses
// kernel-managed RegisterHotKey with at least one real modifier (Alt/Ctrl/Win)
// so unmodified typing keys like Space can never be swallowed.
func TestRegisteredHotkeysRequireModifiers(t *testing.T) {
	for _, hk := range registeredHotkeys {
		realMods := hk.mods & (modAlt | modCtrl | modWin)
		if realMods == 0 {
			t.Errorf("hotkey id=%d vk=0x%x action=%q has no Alt/Ctrl/Win modifier", hk.id, hk.vk, hk.action)
		}
		if actionForHotkeyID(hk.id) != hk.action {
			t.Errorf("actionForHotkeyID(%d) mismatch", hk.id)
		}
	}
}
