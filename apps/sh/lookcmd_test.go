package sh

import (
	"testing"

	"godeep/kernel/input"
)

func TestParseCombo(t *testing.T) {
	for _, c := range []struct {
		in   string
		code uint16
		mods byte
	}{
		{"super+enter", 0x28, input.ModLGUI},
		{"Super+Return", 0x28, input.ModLGUI},
		{"esc", 0x29, 0},
		{"super+shift+2", 0x1f, input.ModLGUI | input.ModLShift},
		{"ctrl+c", 0x06, input.ModLCtrl},
		{"super+plus", 0x2e, input.ModLGUI},
		{"super+left", 0x50, input.ModLGUI},
	} {
		code, mods, err := parseCombo(c.in)
		if err != nil || code != c.code || mods != c.mods {
			t.Errorf("parseCombo(%q) = %#x %#x %v, want %#x %#x", c.in, code, mods, err, c.code, c.mods)
		}
	}
	for _, bad := range []string{"hyper+a", "super+nosuchkey", ""} {
		if _, _, err := parseCombo(bad); err == nil {
			t.Errorf("parseCombo(%q): no error", bad)
		}
	}
	if got := unescapeLook(`ls\n\e[A\\x\t`); got != "ls\n\x1b[A\\x\t" {
		t.Errorf("unescapeLook = %q", got)
	}
}

func TestParseComboModifierAlone(t *testing.T) {
	code, mods, err := parseCombo("super")
	if err != nil || code != input.ModifierUsage+3 || mods != input.ModLGUI {
		t.Fatalf("super: %#x %#x %v", code, mods, err)
	}
	if code, _, err := parseCombo("super+k"); err != nil || code != 0x0e {
		t.Fatalf("super+k: %#x %v", code, err)
	}
}
