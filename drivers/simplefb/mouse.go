package simplefb

import (
	"sync"

	"godeep/kernel/input"
)

// WheelLines is how many lines one wheel click scrolls.
const WheelLines = 3

// Mouse makes the console respond to pointing devices, like gpm on a Linux
// text console:
//
//   - motion moves the pointer (shown from the first motion on); an
//     absolute device (a tablet) puts it where it points;
//   - the wheel (two-finger scroll on a trackpad) scrolls through history,
//     and any key returns to the live screen;
//   - left button: press and drag to select text (drawn inverted); the text
//     is copied when the button is released, a plain click clears;
//   - right or middle button: paste the copied text as typed input. A
//     newline in that text is Enter, so a multi-line selection runs.
//
// While another program owns the keyboard (the desktop), HandleInput does
// nothing: that program has the screen, and a right click must not type
// the selection into its terminal.
//
// Feed it every input event with HandleInput (keyboards' too, so a key
// press ends scrollback).
type Mouse struct {
	C *Console
	// Paste delivers pasted text to the console's input (nil: no paste).
	Paste func([]byte)
	// OnCopy, if set, is called when text is copied (selection release or Cmd+C).
	OnCopy func([]byte)
	// FetchClip, if set, returns external clipboard text for Cmd+V (falling back
	// to the local selection if empty).
	FetchClip func() []byte
	// Speed multiplies pointer motion (0: the console's text scale, so a
	// mouse covers a high-density screen at a usable speed).
	Speed int

	mu   sync.Mutex
	clip string
	// lineOwner, if set and true, means a program has the raw keyboard
	// (the desktop, an editor). Command editing keys are left to it.
	lineOwner func() bool
}

// SetLineOwner tells the console when someone else owns the keyboard.
func (m *Mouse) SetLineOwner(fn func() bool) {
	m.mu.Lock()
	m.lineOwner = fn
	m.mu.Unlock()
}

func (m *Mouse) owned() bool {
	m.mu.Lock()
	fn := m.lineOwner
	m.mu.Unlock()
	return fn != nil && fn()
}

// HandleInput implements kernel.InputHandler.
func (m *Mouse) HandleInput(e input.Event) {
	if m.owned() {
		return
	}
	switch e.Kind {
	case input.Motion:
		s := m.Speed
		if s <= 0 {
			s = m.C.ptrScale()
		}
		m.C.MovePointer(int(e.DX)*s, int(e.DY)*s)
	case input.Absolute:
		m.C.PointTo(int(e.X), int(e.Y), input.AbsMax)
	case input.Wheel:
		m.C.ScrollView(int(e.DY) * WheelLines)
	case input.KeyDown:
		if e.Mods&(input.ModLGUI|input.ModRGUI) != 0 {
			switch e.Code {
			case 0x04: // Cmd+A: select all, the Mac text-field binding
				if t := m.C.SelectAll(); t != "" {
					m.mu.Lock()
					m.clip = t
					m.mu.Unlock()
				}
			case 0x06: // Cmd+C: copy selection to the host clipboard
				t := m.C.SelectEnd()
				m.mu.Lock()
				if t != "" {
					m.clip = t
				} else {
					t = m.clip
				}
				m.mu.Unlock()
				if t != "" && m.OnCopy != nil {
					m.OnCopy([]byte(t))
				}
			case 0x1b: // Cmd+X: cut, which on the console is copy
				t := m.C.SelectEnd()
				m.mu.Lock()
				if t != "" {
					m.clip = t
				} else {
					t = m.clip
				}
				m.mu.Unlock()
				if t != "" && m.OnCopy != nil {
					m.OnCopy([]byte(t))
				}
			case 0x19: // Cmd+V: paste the host clipboard, else the local selection
				m.paste()
			case 0x50: // Cmd+Left: beginning of line
				m.typeBytes([]byte{0x01})
			case 0x4f: // Cmd+Right: end of line
				m.typeBytes([]byte{0x05})
			case 0x2a: // Cmd+Backspace: delete to the beginning of the line
				m.typeBytes([]byte{0x1b, '[', '3', ';', '5', '~'})
			case 0x4c: // Cmd+Forward-delete: delete to the end of the line
				m.typeBytes([]byte{0x0b})
			}
			return
		}
		m.C.ScrollView(-History - m.C.rows)
	case input.Button:
		switch {
		case e.Code == 0 && e.Down:
			m.C.SelectStart()
		case e.Code == 0:
			if t := m.C.SelectEnd(); t != "" {
				m.mu.Lock()
				m.clip = t
				m.mu.Unlock()
				if m.OnCopy != nil {
					m.OnCopy([]byte(t))
				}
			}
		case e.Down && m.Paste != nil:
			m.mu.Lock()
			t := m.clip
			m.mu.Unlock()
			if t != "" {
				m.Paste([]byte(t))
			}
		}
	}
}

func (m *Mouse) paste() {
	if m.Paste == nil {
		return
	}
	var data []byte
	if m.FetchClip != nil {
		data = m.FetchClip()
	}
	if len(data) == 0 {
		m.mu.Lock()
		t := m.clip
		m.mu.Unlock()
		data = []byte(t)
	}
	if len(data) > 0 {
		m.Paste(data)
	}
}

func (m *Mouse) typeBytes(b []byte) {
	if m.Paste != nil && len(b) > 0 {
		m.Paste(b)
	}
}

// Clip is the last copied selection.
func (m *Mouse) Clip() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clip
}

// SetClipboard configures external clipboard callbacks (used by the kernel to
// bridge console Cmd+C / Cmd+V with the host clipboard daemon).
func (m *Mouse) SetClipboard(onCopy func([]byte), fetch func() []byte) {
	m.mu.Lock()
	m.OnCopy = onCopy
	m.FetchClip = fetch
	m.mu.Unlock()
}

// TypeBytes injects raw bytes into the console input channel (used by gooutside
// remote typing).
func (m *Mouse) TypeBytes(b []byte) {
	if m.Paste != nil {
		m.Paste(b)
	}
}

// PasteTo returns a Paste function that types into a console input channel
// without blocking (text beyond the channel's room is dropped).
func PasteTo(in chan<- byte) func([]byte) {
	return func(p []byte) {
		for _, b := range p {
			select {
			case in <- b:
			default:
				return
			}
		}
	}
}
