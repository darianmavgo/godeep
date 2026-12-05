package less

import "unicode/utf8"

// Decoder turns raw terminal bytes into Keys.
type Decoder struct {
	esc  bool
	csi  bool
	ss3  bool
	buf  []byte
	utf8 []byte
}

// Feed consumes one byte and returns any completed Keys.
func (d *Decoder) Feed(b byte) []Key {
	if d.csi {
		d.buf = append(d.buf, b)
		if b >= 0x40 && b <= 0x7e {
			seq := string(d.buf)
			d.csi = false
			d.buf = nil
			if k, ok := decodeCSI(seq); ok {
				return []Key{k}
			}
			return nil
		}
		if len(d.buf) > 16 {
			d.csi = false
			d.buf = nil
		}
		return nil
	}
	if d.ss3 {
		d.ss3 = false
		switch b {
		case 'A':
			return []Key{{Code: Up}}
		case 'B':
			return []Key{{Code: Down}}
		case 'C':
			return []Key{{Code: Right}}
		case 'D':
			return []Key{{Code: Left}}
		case 'H':
			return []Key{{Code: Home}}
		case 'F':
			return []Key{{Code: End}}
		}
		return nil
	}
	if d.esc {
		d.esc = false
		switch b {
		case '[':
			d.csi = true
			d.buf = nil
			return nil
		case 'O':
			d.ss3 = true
			return nil
		case 'v':
			// Alt-v: page up (standard less/emacs binding)
			return []Key{{Code: PageUp}}
		case 'u':
			// Esc-u: clear search highlight
			return []Key{{Code: Escape}}
		case 0x1b:
			return []Key{{Code: Escape}}
		}
		// Unrecognized ESC sequence: emit Escape then decode b.
		out := []Key{{Code: Escape}}
		return append(out, d.Feed(b)...)
	}

	if b == 0x1b {
		d.esc = true
		return nil
	}

	// Control characters.
	switch b {
	case '\r', '\n':
		return []Key{{Code: Enter}}
	case '\t':
		return []Key{{Code: Tab}}
	case 0x7f, 0x08:
		return []Key{{Code: Backspace}}
	case 0x02:
		return []Key{{Code: CtrlB}}
	case 0x03:
		return []Key{{Code: CtrlC}}
	case 0x04:
		return []Key{{Code: CtrlD}}
	case 0x05:
		return []Key{{Code: CtrlE}}
	case 0x06:
		return []Key{{Code: CtrlF}}
	case 0x07:
		return []Key{{Code: CtrlG}}
	case 0x0c:
		return []Key{{Code: CtrlL}}
	case 0x0e:
		return []Key{{Code: CtrlN}}
	case 0x10:
		return []Key{{Code: CtrlP}}
	case 0x15:
		return []Key{{Code: CtrlU}}
	case 0x16:
		return []Key{{Code: CtrlV}}
	case 0x19:
		return []Key{{Code: CtrlY}}
	}
	if b < 0x20 {
		return nil
	}

	// Printable ASCII fast path.
	if b < 0x80 && len(d.utf8) == 0 {
		return []Key{{Rune: rune(b)}}
	}

	// UTF-8 multi-byte accumulation.
	d.utf8 = append(d.utf8, b)
	if utf8.FullRune(d.utf8) {
		r, _ := utf8.DecodeRune(d.utf8)
		d.utf8 = nil
		return []Key{{Rune: r}}
	}
	if len(d.utf8) >= 4 {
		d.utf8 = nil
	}
	return nil
}

// Flush emits a pending lone Escape after a short timeout.
func (d *Decoder) Flush() []Key {
	if d.esc {
		d.esc = false
		return []Key{{Code: Escape}}
	}
	return nil
}

func decodeCSI(seq string) (Key, bool) {
	switch seq {
	case "A":
		return Key{Code: Up}, true
	case "B":
		return Key{Code: Down}, true
	case "C":
		return Key{Code: Right}, true
	case "D":
		return Key{Code: Left}, true
	case "H", "1~", "7~":
		return Key{Code: Home}, true
	case "F", "4~", "8~":
		return Key{Code: End}, true
	case "3~":
		return Key{Code: Delete}, true
	case "5~":
		return Key{Code: PageUp}, true
	case "6~":
		return Key{Code: PageDown}, true
	}
	return Key{}, false
}
