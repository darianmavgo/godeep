package kernel

import (
	"testing"

	"godeep/kernel/input"
	"godeep/pkg/gooutside"
)

func TestDesktopAbsMaxMatchesInput(t *testing.T) {
	if gooutside.DesktopAbsMax != input.AbsMax {
		t.Fatalf("gooutside.DesktopAbsMax = %d, input.AbsMax = %d", gooutside.DesktopAbsMax, input.AbsMax)
	}
}

func TestKeyBytes(t *testing.T) {
	for _, c := range []struct {
		code uint16
		mods byte
		want string
	}{
		{0x04, 0, "a"},
		{0x04, input.ModLShift, "A"},
		{0x06, input.ModLCtrl, "\x03"},
		{0x04, input.ModLGUI, ""},
		{0x104, 0, ""},
	} {
		if got := string(keyBytes(c.code, c.mods)); got != c.want {
			t.Errorf("key %#x with %#x types %q, want %q", c.code, c.mods, got, c.want)
		}
	}
}
