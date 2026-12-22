package sh

import (
	"strings"

	"godeep/kernel/input"
)

// filesWants: the Files window has the keyboard and e is a Command key of
// its own.
func (dk *desktop) filesWants(e input.Event) bool {
	mods := heldKinds(e.Mods)
	if mods&input.ModLGUI == 0 {
		return false
	}
	w := dk.m.FocusedNow()
	return w != nil && strings.HasPrefix(w.TitleNow(), filesTitle) && filesKey(e.Code, mods)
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
