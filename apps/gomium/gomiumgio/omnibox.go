package gomiumgio

import (
	"image"
	"image/color"
	"math"
	"strings"
	"time"
	"unicode"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"
)

// omniboxPointer is the pointer state of the address field, as Chrome's
// omnibox on macOS keeps it.
type omniboxPointer struct {
	tag        int
	hovered    bool
	focused    bool // the field had focus before this frame's pointer events
	focusAsked bool
	told       bool // focusedBar has heard of the focus

	pressing        bool
	selectOnRelease bool
	pressAt         f32.Point
	right           int // left edge of the star and pills, in field coordinates
	left            int // right edge of the buttons before the address, 0 without
	rect            image.Rectangle
	editor          image.Rectangle // the text editor, in field coordinates

	padding   bool // the press landed outside the editor itself
	anchor    int
	dragTo    float32
	dragged   bool
	clicks    int
	lastPress time.Duration
	lastAt    f32.Point
	settleAll bool
	settlePad bool
}

// omniboxEvents applies hover and click-to-select before the field is painted.
func (w *Tab) omniboxEvents(gtx layout.Context) {
	o := &w.omni
	slop := float32(gtx.Dp(4))
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &o.tag,
			Kinds:  pointer.Enter | pointer.Leave | pointer.Move | pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel,
		})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch e.Kind {
		case pointer.Enter, pointer.Move:
			o.hovered = true
		case pointer.Leave:
			o.hovered = false
		case pointer.Press:
			o.hovered = true
			if e.Buttons == pointer.ButtonSecondary {
				w.addressMenu(gtx, e.Position.Round())
				continue
			}
			if e.Buttons != pointer.ButtonPrimary {
				continue
			}
			if o.right > 0 && int(e.Position.X) >= o.right || int(e.Position.X) < o.left {
				continue
			}
			o.pressing = true
			o.pressAt = e.Position
			o.dragTo = e.Position.X
			o.dragged = false
			o.selectOnRelease = !o.focused && e.Modifiers == 0
			o.focused = true
			o.focusAsked = true
			gtx.Execute(key.FocusCmd{Tag: &w.bar})
			pt := image.Pt(int(e.Position.X), int(e.Position.Y))
			o.padding = !pt.In(o.editor)
			if o.padding {
				if e.Time-o.lastPress < 500*time.Millisecond && dist(o.lastAt, e.Position) <= slop {
					o.clicks++
				} else {
					o.clicks = 1
				}
				o.lastPress, o.lastAt = e.Time, e.Position
			} else {
				o.clicks = 1
			}
			if o.selectOnRelease {
				w.bar.SetCaret(w.bar.Len(), 0)
			}
			if o.padding {
				o.settlePad = true
			}
		case pointer.Drag:
			if o.pressing {
				o.dragTo = e.Position.X
				if dist(o.pressAt, e.Position) > slop {
					o.selectOnRelease = false
					o.dragged = true
				}
				if o.padding {
					o.settlePad = true
				}
			}
		case pointer.Release:
			if o.pressing {
				o.dragTo = e.Position.X
				if o.selectOnRelease && dist(o.pressAt, e.Position) <= slop {
					o.settleAll = true
					w.bar.SetCaret(w.bar.Len(), 0)
				} else if o.padding {
					o.settlePad = true
				}
			}
			o.pressing, o.selectOnRelease = false, false
		case pointer.Cancel:
			o.pressing, o.selectOnRelease = false, false
			o.settlePad, o.settleAll = false, false
		}
	}
}

// omniboxSettle finishes the pointer gesture after the editor has seen it,
// so the editor's own caret placement cannot undo the Chrome behavior.
func (w *Tab) omniboxSettle(gtx layout.Context) {
	o := &w.omni
	changed := false
	switch {
	case o.settleAll:
		w.bar.SetCaret(w.bar.Len(), 0)
		changed = true
	case o.settlePad && !o.selectOnRelease:
		at := w.omniboxIndex(o.dragTo)
		o.anchor = w.omniboxIndex(o.pressAt.X)
		switch {
		case o.clicks >= 3:
			w.bar.SetCaret(w.bar.Len(), 0)
		case o.clicks == 2:
			a, b := wordAround([]rune(w.bar.Text()), o.anchor)
			w.bar.SetCaret(a, b)
		case o.dragged:
			w.bar.SetCaret(o.anchor, at)
		default:
			w.bar.SetCaret(at, at)
		}
		changed = true
	case o.settlePad && o.selectOnRelease:
		o.anchor = w.omniboxIndex(o.pressAt.X)
	}
	o.settleAll, o.settlePad = false, false
	if changed {
		gtx.Execute(op.InvalidateCmd{})
	}
}

// omniboxIndex is the caret position nearest field-coordinate x.
func (w *Tab) omniboxIndex(x float32) int {
	n := w.bar.Len()
	if n == 0 {
		return 0
	}
	local := x - float32(w.omni.editor.Min.X)
	var buf [4]widget.Region
	best, bestD := 0, float32(math.MaxFloat32)
	consider := func(i int, edge float32) {
		d := edge - local
		if d < 0 {
			d = -d
		}
		if d < bestD {
			best, bestD = i, d
		}
	}
	for i := 0; i < n; i++ {
		rs := w.bar.Regions(i, i+1, buf[:0])
		if len(rs) == 0 {
			continue
		}
		b := rs[0].Bounds
		consider(i, float32(b.Min.X))
		consider(i+1, float32(b.Max.X))
	}
	return best
}

func wordAround(r []rune, i int) (int, int) {
	if len(r) == 0 {
		return 0, 0
	}
	if i >= len(r) {
		i = len(r) - 1
	}
	if i < 0 {
		i = 0
	}
	class := func(c rune) int {
		switch {
		case unicode.IsLetter(c) || unicode.IsDigit(c) || c == '_':
			return 1
		case unicode.IsSpace(c):
			return 2
		}
		return 3
	}
	k := class(r[i])
	a, b := i, i+1
	for a > 0 && class(r[a-1]) == k {
		a--
	}
	for b < len(r) && class(r[b]) == k {
		b++
	}
	return a, b
}

func dist(a, b f32.Point) float32 {
	return float32(math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y)))
}

// omniboxFill is the resting, hovered or focused fill of the address field.
func (w *Tab) omniboxFill(focused bool) color.NRGBA {
	c := w.pal.field
	if focused || !w.omni.hovered {
		return c
	}
	// Chrome darkens the unfocused omnibox a little under the pointer.
	ink := w.pal.ink
	mix := func(a, b uint8) uint8 { return uint8((int(a)*11 + int(b)) / 12) }
	return color.NRGBA{R: mix(c.R, ink.R), G: mix(c.G, ink.G), B: mix(c.B, ink.B), A: 0xff}
}

// omniboxInput covers the whole pill so padding and the search icon take
// the same hover and clicks as the text. It lets events through to the editor.
func (w *Tab) omniboxInput(gtx layout.Context, sz image.Point) {
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &w.omni.tag)
	textRight := sz.X
	if w.omni.right > 0 && w.omni.right < sz.X {
		textRight = w.omni.right
	}
	defer clip.Rect{Min: image.Pt(w.omni.left, 0), Max: image.Pt(textRight, sz.Y)}.Push(gtx.Ops).Pop()
	pointer.CursorText.Add(gtx.Ops)
}

// setAddress says what the address field is to show. What a person is typing
// stays until they press Enter or Escape, as in Chrome.
func (w *Tab) setAddress(s string) {
	w.address = s
	if w.typed || w.bar.Text() == s {
		return
	}
	w.bar.SetText(s)
	w.barWas = s
	if w.omni.focused { // ready to be typed over
		w.bar.SetCaret(w.bar.Len(), 0)
	}
}

// addressNow is the address of the tab, whatever is being typed.
func (w *Tab) addressNow() string {
	if w.typed {
		return w.address
	}
	return w.bar.Text()
}

// sentOn gives up what is typed, as the tab goes somewhere else. A page that
// goes on by itself doesn't take it from someone who is still typing.
func (w *Tab) sentOn() {
	if !w.byPage || !w.omni.focused {
		w.typed = false
	}
}

// shownAddress is how the address of the page is written while nobody works on
// it: as in Chrome without the scheme and www., the site apart from what follows
// it, which is dimmed. It is "" when the field shows its text as it is. What the
// scheme says is in the chip before it (chipOf).
func (w *Tab) shownAddress(focused bool) (host, rest string) {
	if focused || w.typed {
		return "", ""
	}
	s := w.bar.Text()
	if file, ok := strings.CutPrefix(s, "file://"); ok {
		if len(file) > 2 && file[0] == '/' && file[2] == ':' {
			file = file[1:]
		}
		return file, ""
	}
	after, secure := strings.CutPrefix(s, "https://")
	if !secure {
		if after, secure = strings.CutPrefix(s, "http://"); !secure {
			return "", ""
		}
	}
	after = strings.TrimPrefix(after, "www.") // what is not encrypted says so before the address
	n := strings.IndexAny(after, "/?#")
	if n < 0 {
		n = len(after)
	}
	if n == 0 || strings.Contains(after[:n], "@") {
		return "", ""
	}
	if after[n:] == "/" {
		after = after[:n]
	}
	return after[:n], after[n:]
}

// restingAddress draws shownAddress in r.
func (w *Tab) restingAddress(gtx layout.Context, host, rest string, r image.Rectangle) {
	w.win.labelMid(gtx, host, addressSize, w.pal.ink, r)
	r.Min.X += w.win.labelWidth(gtx, host, addressSize)
	if rest != "" && r.Min.X < r.Max.X {
		w.win.labelMid(gtx, rest, addressSize, w.pal.dim, r)
	}
}
