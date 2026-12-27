package keyboard

import "testing"

// Which keys type something with AltGr is what the keyboard in use says; the one of the
// United States has no such keys.
func TestAltGr(t *testing.T) {
	layout, _, _ := getKeyboardLayout.Call(0)
	if layout&0xffffffff != 0x04090409 {
		t.Skipf("the keyboard is %#x", layout)
	}
	for _, n := range []string{"C", "B", "Q", "2", "[", "F8", "←"} {
		if typesWithAltGr(layout, n, false) || typesWithAltGr(layout, n, true) {
			t.Errorf("%s types something", n)
		}
	}
}
