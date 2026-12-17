package sh

import (
	"strings"

	"godeep/kernel/input"
)

// featureKey handles the Mac's keys for the desktop's own tools, before
// any keybinding profile: take says the key is one of them, pass that the
// focused window gets it (Files's own shortcuts).
func (dk *desktop) featureKey(e input.Event, act func(kind string, arg int, flag bool)) (take, pass bool) {
	mods := heldKinds(e.Mods)
	if mods&input.ModLGUI != 0 {
		if w := dk.m.FocusedNow(); w != nil && strings.HasPrefix(w.TitleNow(), filesTitle) && filesKey(e.Code, mods) {
			return true, true
		}
	}
	kind, arg := "", 0
	switch {
	case mods == input.ModLCtrl && e.Code == 0x52: // Ctrl+Up: Mission Control
		kind = "mission"
	case mods == input.ModLGUI|input.ModLShift && e.Code == 0x20: // Shift+Cmd+3
		kind, arg = "shot", 0
	case mods == input.ModLGUI|input.ModLShift && e.Code == 0x21: // Shift+Cmd+4
		kind, arg = "shot", 2
	case mods == input.ModLGUI|input.ModLShift && e.Code == 0x22: // Shift+Cmd+5
		kind = "shot_menu"
	case mods == input.ModLGUI|input.ModLAlt && e.Code == 0x2e: // Opt+Cmd+=
		kind, arg = "zoom", 1
	case mods == input.ModLGUI|input.ModLAlt && e.Code == 0x2d: // Opt+Cmd+-
		kind, arg = "zoom", -1
	case mods == input.ModLCtrl && e.Code == 0x2c && dk.layouts.Load() > 1: // Ctrl+Space
		kind = "next_layout"
	case mods == input.ModLGUI && e.Code == 0x36: // Cmd+,
		kind = "settings"
	case mods == input.ModLGUI && e.Code == 0x3e: // Cmd+F5
		kind = "narrator"
	default:
		return false, false
	}
	if e.Kind == input.KeyDown {
		act(kind, arg, false)
	}
	return true, false
}

// heldKinds folds the right-hand modifiers into the left ones.
func heldKinds(m byte) byte { return m&0x0f | m>>4 }

// filesKey says whether the Files window wants this Command key.
func filesKey(code uint16, mods byte) bool {
	switch mods {
	case input.ModLGUI:
		switch code {
		case 0x2a, 0x52, 0x51, 0x2f, 0x12: // delete, up, down, [, O
			return true
		}
	case input.ModLGUI | input.ModLShift:
		return code == 0x11 // N
	}
	return false
}
