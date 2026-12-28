package gomiumgio

import (
	"runtime"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"godeep/pkg/gioapp"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// wheelTurn is what a wheel or a trackpad sent, in CSS px, at a point of the
// document.
type wheelTurn struct {
	x, y, dx, dy float64
	held         content.Held
	told         bool // it has scrolled: the page only hears of it
	row          int
	notches      float64 // of the wheel, down
}

// wheelRow is turns that follow one another at one place. Once a script has let
// the first scroll, the window doesn't wait for scripts at the others, as in
// Chromium (MouseWheelPhaseHandler, MouseWheelEventQueue).
type wheelRow struct {
	n    int
	at   f32.Point
	mods key.Modifiers
	last time.Time
	free bool
}

const (
	rowTime = 500 * time.Millisecond
	rowWay  = 10 // px
)

// rowOf is the row that e belongs to.
func (w *Tab) rowOf(now time.Time, e pointer.Event) int {
	r := &w.web.row
	if d := e.Position.Sub(r.at); now.Sub(r.last) > rowTime || d.X*d.X+d.Y*d.Y >= rowWay*rowWay || e.Modifiers != r.mods {
		*r = wheelRow{n: r.n + 1, at: e.Position, mods: e.Modifiers}
	}
	r.last = now
	return r.n
}

// maxTurns is how many turns wait for the page. More are added to the last.
const maxTurns = 32

// notch is what Gio makes of one notch of a wheel, in px.
func notch(gtx layout.Context) float64 {
	switch runtime.GOOS {
	case "windows":
		return 120 // WHEEL_DELTA
	case "godeep":
		return float64(gtx.Dp(gioapp.WheelStep))
	}
	return 10 // of X11 and Wayland
}

func turnOf(gtx layout.Context, e pointer.Event, scale, scrollX, scrollY float64) wheelTurn {
	return wheelTurn{x: float64(e.Position.X)/scale + scrollX, y: float64(e.Position.Y)/scale + scrollY,
		dx: float64(e.Scroll.X) / scale, dy: float64(e.Scroll.Y) / scale, held: held(e.Modifiers), notches: float64(e.Scroll.Y) / notch(gtx)}
}

// tellWheel keeps t for the page's scripts. Turns that wait for them come as one.
func (w *Tab) tellWheel(t wheelTurn) {
	ws := &w.web
	if n := len(ws.turns); n > 0 {
		if last := &ws.turns[n-1]; last.told == t.told && last.row == t.row && last.held == t.held && (last.x == t.x && last.y == t.y || n >= maxTurns) {
			t.dx, t.dy, t.notches = t.dx+last.dx, t.dy+last.dy, t.notches+last.notches
			*last = t
			return
		}
	}
	ws.turns = append(ws.turns, t)
}

// runWheel tells the page of what waits, and scrolls by what no script has kept
// from that.
func (w *Tab) runWheel(gtx layout.Context) {
	ws := &w.web
	for len(ws.turns) > 0 && ws.page != nil {
		t := ws.turns[0]
		ws.turns = ws.turns[1:]
		if !t.told && ws.row.free && ws.row.n == t.row {
			t.told = true
			w.scrollAt(gtx, t)
		}
		w.script(func(p *content.Page, _ *dom.Node) content.ClickResult {
			p.Held = t.held
			return p.WheelEvent(t.x, t.y, t.dx, t.dy, t.told)
		}, func(res content.ClickResult) {
			w.applyWebResult(res, 0)
			if res.Default && !t.told {
				ws.unstopped = append(ws.unstopped, t)
				ws.row.free = ws.row.free || ws.row.n == t.row
			}
			w.poke()
		})
	}
	if ws.page == nil {
		return
	}
	free := ws.unstopped
	ws.unstopped = nil
	for _, t := range free {
		w.scrollAt(gtx, t)
	}
}

// scrollAt scrolls what is under the mouse, or the window.
func (w *Tab) scrollAt(gtx layout.Context, t wheelTurn) {
	if w.wheelZoom(t) {
		return
	}
	if !w.innerWheel(gtx, t.x, t.y, t.dx, t.dy) {
		w.scrollWheel(t.dy)
		w.acrossWheel(t.dx)
	}
}
