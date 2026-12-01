package sh

import (
	"testing"

	"godeep/kernel/input"
)

func TestQuitKey(t *testing.T) {
	for _, c := range []struct {
		code uint16
		mods byte
		want string
	}{
		{0x28, 0, "halt"}, {0x58, 0, "halt"}, {0x16, 0, "halt"}, {0x16, input.ModLShift, "halt"},
		{0x15, 0, "reboot"}, {0x06, 0, "quit"}, {0x14, input.ModLGUI, "quit"},
		{0x29, 0, "esc"}, {0x04, 0, ""}, {0x16, input.ModLGUI, ""},
	} {
		if got := quitKey(input.Event{Kind: input.KeyDown, Code: c.code, Mods: c.mods}); got != c.want {
			t.Errorf("code %#x mods %#x: %q, want %q", c.code, c.mods, got, c.want)
		}
	}
}
