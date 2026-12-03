// Copyright 2026 The godeep Authors. Licensed like the rest of tcell (Apache 2.0).

package tcell

// godeep: a terminal supplied by the program that embeds tcell, for
// systems without /dev/tty (godeep runs every program in one address space,
// and a program's terminal is a value it is handed).

import (
	"errors"
	"io"
	"os"

	"github.com/micro-editor/tcell/v2/terminfo"
)

// TTY is a terminal handed to NewTerminfoScreenFromTTY.
type TTY interface {
	// Read returns raw input bytes, and an error once the terminal is
	// stopped, which ends the screen's input loop.
	io.Reader
	io.Writer
	// Start puts the terminal in raw mode; Stop restores it and makes
	// Read return.
	Start() error
	Stop()
	// Size is the window in cells, or 0, 0 if it is not known.
	Size() (cols, rows int)
	// NotifyResize arranges for resized to be called when Size changes.
	NotifyResize(resized func())
}

type resizeSignal struct{}

func (resizeSignal) String() string { return "window resized" }
func (resizeSignal) Signal()        {}

// NewTerminfoScreenFromTTY is NewTerminfoScreen on tty, for the terminal
// type term (xterm-256color if empty).
func NewTerminfoScreenFromTTY(tty TTY, term string) (Screen, error) {
	if term == "" {
		term = "xterm-256color"
	}
	ti, e := terminfo.LookupTerminfo(term)
	if e != nil {
		return nil, e
	}
	t := &tScreen{ti: ti, tty: tty}
	t.keyexist = make(map[Key]bool)
	t.keycodes = make(map[string]*tKeyCode)
	if len(ti.Mouse) > 0 {
		t.mouse = []byte(ti.Mouse)
	}
	t.prepareKeys()
	t.buildAcsMap()
	t.sigwinch = make(chan os.Signal, 10)
	t.fallback = make(map[rune]string)
	for k, v := range RuneFallbacks {
		t.fallback[k] = v
	}
	return t, nil
}

func (t *tScreen) ttyInit() error {
	if err := t.tty.Start(); err != nil {
		return err
	}
	t.in, t.out = t.tty, t.tty
	t.tty.NotifyResize(func() {
		select {
		case t.sigwinch <- resizeSignal{}:
		default:
		}
	})
	if w, h, e := t.ttySize(); e == nil {
		t.cells.Resize(w, h)
	}
	return nil
}

func (t *tScreen) ttyFini() {
	<-t.indoneq
	t.tty.Stop()
}

func (t *tScreen) ttySize() (int, int, error) {
	w, h := t.tty.Size()
	if w <= 0 || h <= 0 {
		if t.ti.Columns > 0 && t.ti.Lines > 0 {
			return t.ti.Columns, t.ti.Lines, nil
		}
		return -1, -1, errors.New("tcell: terminal size unknown")
	}
	return w, h, nil
}
