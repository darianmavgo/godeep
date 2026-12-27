package devtools

import (
	"encoding/json"
	"image"

	"godeep/pkg/web/content"
)

// PausedOver is what Chromium's PausedInDebuggerTool shows over a page that the debugger
// holds: its message, a button to go on and one to step. The page's goroutine is held too,
// so this is for the window's.
type PausedOver struct{ o *Overlay }

// Paused is the message over the page while the debugger holds it, else "". Any goroutine
// may ask. Of a session with a tab the one with its page is meant, here and below.
func (s *Session) Paused() string {
	m, _ := s.Shown().pausedFor.Load().(string)
	return m
}

// PausedOver makes one for s.
func (s *Session) PausedOver() *PausedOver {
	o := &Overlay{s: s.Shown(), on: true, scale: 1}
	o.tool = &tool{page: "paused", forward: true, draw: func() { o.draws.do("drawPausedInDebuggerMessage", s.Paused()) },
		heard: func(m json.RawMessage) {
			switch string(m) {
			case `"resume"`:
				s.GoOn()
			case `"stepOver"`:
				s.StepOver()
			}
		}}
	return &PausedOver{o}
}

// GoOn has the script that the debugger holds go on, and StepOver has it go on to the
// next line. Any goroutine may call them.
func (s *Session) GoOn()     { s.goesOn((*debugger).resume) }
func (s *Session) StepOver() { s.goesOn((*debugger).stepOver) }

func (s *Session) goesOn(how func(*debugger, *Call) (any, error)) {
	s = s.Shown()
	s.give(func(*content.Page) {
		if d := s.debug; d != nil && d.h != nil && d.h.paused {
			_, _ = how(d, &Call{})
		}
	}, true)
}

// Picture is what it shows, for a view of size at scale pixels for each of its own.
func (p *PausedOver) Picture(size image.Point, scale, zoom float64) *image.NRGBA {
	// The page of an overlay is painted on something opaque: what it has of its own is
	// how it differs on black and on white.
	on := [2]*image.NRGBA{image.NewNRGBA(image.Rectangle{Max: size}), image.NewNRGBA(image.Rectangle{Max: size})}
	for i, pic := range on {
		for j := range pic.Pix {
			if j%4 == 3 || i == 1 {
				pic.Pix[j] = 0xff
			}
		}
		p.o.Paint(pic, scale, zoom)
	}
	black, white := on[0].Pix, on[1].Pix
	for i := 0; i < len(black); i += 4 {
		a := 255 - (int(white[i+1]) - int(black[i+1]))
		for c := range 3 {
			if a > 0 {
				black[i+c] = uint8(min(255, int(black[i+c])*255/a))
			}
		}
		black[i+3] = uint8(max(0, min(255, a)))
	}
	return on[0]
}

// MouseMove, MouseDown and MouseUp tell it of the mouse, as those of Overlay.
func (p *PausedOver) MouseMove(x, y float64) { p.o.MouseMove(x, y, content.Held{}) }
func (p *PausedOver) MouseDown(x, y float64) { p.o.MouseDown(x, y, content.Held{}) }
func (p *PausedOver) MouseUp(x, y float64)   { p.o.MouseUp(x, y) }

// Close ends its page.
func (p *PausedOver) Close() { p.o.draws.close() }
