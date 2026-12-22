// Package docgio draws the doc editor (apps/doc) in a Gio window, the way
// Zed opens a file: the desktop style's page, line numbers down the left, the current
// line lit, no chrome but a status line. It only draws doc.Editor's
// Layout and turns Gio's input into doc.Keys; the editor decides the
// rest. One goroutine (the window's) owns it.
package docgio

import (
	"fmt"
	"image"
	"image/color"
	"io"
	"strings"
	"time"
	"unicode"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"godeep/apps/doc"
	"godeep/kernel/style"
	"godeep/pkg/panel"
)

// colors are the page's, from the house look (pkg/panel).
type colors struct {
	bg, lineBg, gutterFg, gutterCur, fg, heading, quoteFg, codeFg, codeBg, border, caret, statusBg, statusFg color.NRGBA
}

func colorsOf(th *material.Theme) colors {
	l := panel.Look(th)
	return colors{
		bg: l.Page, lineBg: l.Card, gutterFg: style.Mix(l.Text, l.Page, 0.4), gutterCur: l.Text,
		fg: l.Text, heading: l.Text, quoteFg: l.Muted, codeFg: style.Good, codeBg: l.Card,
		border: l.Control, caret: l.Accent, statusBg: l.Side, statusFg: l.Muted,
	}
}

// Saver writes the document; it runs on the window's goroutine.
type Saver func() error

// Window is the editor's window state.
type Window struct {
	th    *material.Theme
	c     colors
	ed    *doc.Editor
	save  Saver
	close func()

	top      int // the first view row shown
	view     doc.View
	rows     []drawn // where the shown rows are, for clicks
	textX    int
	focused  bool
	changed  time.Time // the last edit, for autosave
	saveErr  string
	advances map[unit.Sp]float32
}

type drawn struct {
	row  int // index into view.Rows
	y, h int
	adv  float32
}

// AutosaveAfter is how long after the last change the document is saved.
const AutosaveAfter = time.Second

// New makes the window's state; save writes ed.Doc, close ends the window.
func New(th *material.Theme, ed *doc.Editor, save Saver, close func()) *Window {
	return &Window{th: th, c: colorsOf(th), ed: ed, save: save, close: close, advances: map[unit.Sp]float32{}}
}

// Closed saves what is left; call it once the window is gone.
func (w *Window) Closed() { w.flush() }

func (w *Window) flush() {
	if !w.ed.Dirty || w.save == nil {
		return
	}
	if err := w.save(); err != nil {
		w.saveErr = err.Error()
		return
	}
	w.saveErr = ""
	w.ed.MarkSaved()
}

func size(style string) unit.Sp {
	switch doc.Block(style) {
	case "h1":
		return 24
	case "h2":
		return 19
	case "h3":
		return 16
	}
	return 14
}

// advance is a column's width at size sp (the font is monospaced).
func (w *Window) advance(gtx layout.Context, sp unit.Sp) float32 {
	if a, ok := w.advances[sp]; ok {
		return a
	}
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(1<<24, 1<<24)}
	l := material.Label(w.th, sp, strings.Repeat("0", 32))
	l.MaxLines = 1
	d := l.Layout(g)
	m.Stop()
	a := float32(d.Size.X) / 32
	if a <= 0 {
		a = float32(gtx.Sp(sp)) * 0.6
	}
	w.advances[sp] = a
	return a
}

func lineHeight(gtx layout.Context, sp unit.Sp) int {
	return gtx.Sp(sp) * 17 / 10
}

// Frame handles the input, then draws.
func (w *Window) Frame(gtx layout.Context) {
	tag := w
	if !w.focused {
		gtx.Execute(key.FocusCmd{Tag: tag})
		w.focused = true
	}
	w.events(gtx, tag)
	if w.ed.Dirty && !w.changed.IsZero() && gtx.Now.Sub(w.changed) >= AutosaveAfter {
		w.flush()
	}
	if w.ed.Dirty {
		gtx.Execute(op.InvalidateCmd{At: w.changed.Add(AutosaveAfter)})
	}

	paint.Fill(gtx.Ops, w.c.bg)
	full := gtx.Constraints.Max
	area := clip.Rect{Max: full}.Push(gtx.Ops)
	event.Op(gtx.Ops, tag)
	area.Pop()

	statusH := lineHeight(gtx, 12)
	pad := gtx.Dp(12)
	body := full.Y - statusH
	gutterCols := doc.GutterWidth(len(w.ed.Doc.Lines))
	gutterW := int(w.advance(gtx, 13) * float32(gutterCols))
	w.textX = pad + gutterW
	avail := max(1, full.X-w.textX-pad)
	w.view = w.ed.Layout(func(style string) int { return max(8, int(float32(avail)/w.advance(gtx, size(style)))) })

	// Keep the cursor's row on screen.
	w.top = min(w.top, max(0, len(w.view.Rows)-1))
	if w.view.CurRow < w.top {
		w.top = w.view.CurRow
	}
	for w.top < w.view.CurRow {
		h := pad
		for i := w.top; i <= w.view.CurRow; i++ {
			h += lineHeight(gtx, size(w.view.Rows[i].Style))
		}
		if h <= body {
			break
		}
		w.top++
	}
	w.ed.Page = max(1, body/lineHeight(gtx, 14)-1)

	w.rows = w.rows[:0]
	y := pad
	last := -1
	if w.top > 0 {
		last = w.view.Rows[w.top-1].Line
	}
	curLine := w.ed.Cur.Line
	for i := w.top; i < len(w.view.Rows) && y < body; i++ {
		r := w.view.Rows[i]
		sp := size(r.Style)
		h := lineHeight(gtx, sp)
		adv := w.advance(gtx, sp)
		if r.Line == curLine && !r.Border {
			fill(gtx, image.Rect(0, y, full.X, y+h), w.c.lineBg)
		}
		if doc.Block(r.Style) == "code" {
			fill(gtx, image.Rect(w.textX-gtx.Dp(4), y, full.X-pad, y+h), w.c.codeBg)
		}
		if r.Line != last {
			c := w.c.gutterFg
			if r.Line == curLine {
				c = w.c.gutterCur
			}
			num := fmt.Sprintf("%*d", gutterCols-2, r.Line+1)
			w.label(gtx, pad, y+(h-lineHeight(gtx, 13))/2, 13, num, c, font.Normal, font.Regular)
		}
		last = r.Line
		c, weight, slant := w.look(r)
		w.label(gtx, w.textX, y, sp, r.Text, c, weight, slant)
		if doc.Block(r.Style) == "done" && r.Prefix < len([]rune(r.Text)) {
			x0 := w.textX + int(adv*float32(r.Prefix))
			x1 := w.textX + int(adv*float32(len([]rune(r.Text))))
			fill(gtx, image.Rect(x0, y+h/2, x1, y+h/2+max(1, gtx.Dp(1))), w.c.quoteFg)
		}
		if i == w.view.CurRow {
			x := w.textX + int(adv*float32(w.view.CurColumn))
			fill(gtx, image.Rect(x, y+h/8, x+max(2, gtx.Dp(2)), y+h-h/8), w.c.caret)
		}
		w.rows = append(w.rows, drawn{row: i, y: y, h: h, adv: adv})
		y += h
	}

	// The status line.
	fill(gtx, image.Rect(0, body, full.X, full.Y), w.c.statusBg)
	state := "saved"
	if w.ed.Dirty {
		state = "edited"
	}
	if w.saveErr != "" {
		state = "not saved: " + w.saveErr
	}
	where := fmt.Sprintf("Ln %d", w.ed.Cur.Line+1)
	if t := w.ed.Doc.Lines[w.ed.Cur.Line].Table; t != nil {
		where += fmt.Sprintf(", row %d, col %d (%s)", w.ed.Cur.Row+1, w.ed.Cur.Col+1, tableName(t.Name))
	}
	status := fmt.Sprintf("%s · %s · %s", w.ed.Title(), state, where)
	if w.ed.Note != "" {
		status += " · " + w.ed.Note
	}
	w.label(gtx, pad, body+(statusH-lineHeight(gtx, 12))/2, 12, status, w.c.statusFg, font.Normal, font.Regular)
	hint := "Ctrl+T table · Ctrl+G borders · Ctrl+1-3 headings"
	hw := int(w.advance(gtx, 12) * float32(len(hint)))
	if hw+pad*2 < full.X-int(w.advance(gtx, 12)*float32(len([]rune(status)))) {
		w.label(gtx, full.X-pad-hw, body+(statusH-lineHeight(gtx, 12))/2, 12, hint, w.c.gutterFg, font.Normal, font.Regular)
	}
}

func tableName(n string) string {
	if n == "" {
		return "new table"
	}
	return n
}

func (w *Window) look(r doc.Row) (color.NRGBA, font.Weight, font.Style) {
	c, wt, st := w.c.fg, font.Normal, font.Regular
	switch doc.Block(r.Style) {
	case "h1", "h2", "h3":
		c, wt = w.c.heading, font.Bold
	case "quote":
		c, st = w.c.quoteFg, font.Italic
	case "code":
		c = w.c.codeFg
	case "done":
		c = w.c.quoteFg
	}
	if r.Border {
		c = w.c.border
	}
	if doc.Has(r.Style, "bold") {
		wt = font.Bold
	}
	if doc.Has(r.Style, "italic") {
		st = font.Italic
	}
	return c, wt, st
}

func (w *Window) label(gtx layout.Context, x, y int, sp unit.Sp, s string, c color.NRGBA, wt font.Weight, st font.Style) {
	if s == "" {
		return
	}
	defer op.Offset(image.Pt(x, y+(lineHeight(gtx, sp)-gtx.Sp(sp)*13/10)/2)).Push(gtx.Ops).Pop()
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(1<<24, lineHeight(gtx, sp))}
	l := material.Label(w.th, sp, s)
	l.Color = c
	l.MaxLines = 1
	l.Font.Weight = wt
	l.Font.Style = st
	l.Layout(g)
}

func fill(gtx layout.Context, r image.Rectangle, c color.NRGBA) {
	paint.FillShape(gtx.Ops, c, clip.Rect(r).Op())
}

// events turns Gio's input into the editor's keys, clicks and pastes.
func (w *Window) events(gtx layout.Context, tag event.Tag) {
	mods := key.ModCtrl | key.ModShift | key.ModAlt | key.ModCommand
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: tag},
			key.Filter{Focus: tag, Optional: mods},
			key.Filter{Focus: tag, Name: key.NameTab, Optional: key.ModShift},
			pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Scroll, ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}},
			transfer.TargetFilter{Target: tag, Type: "application/text"},
		)
		if !ok {
			return
		}
		switch e := ev.(type) {
		case key.FocusEvent:
			w.focused = e.Focus
		case key.EditEvent:
			w.ed.Insert(e.Text)
		case key.Event:
			if e.State == key.Press {
				w.key(gtx, tag, e)
			}
		case transfer.DataEvent:
			if r := e.Open(); r != nil {
				b, _ := io.ReadAll(io.LimitReader(r, 1<<20))
				r.Close()
				w.ed.Insert(string(b))
			}
		case pointer.Event:
			switch e.Kind {
			case pointer.Press:
				gtx.Execute(key.FocusCmd{Tag: tag})
				w.click(e.Position)
			case pointer.Scroll:
				step := int(e.Scroll.Y / float32(max(1, lineHeight(gtx, 14))))
				if step == 0 && e.Scroll.Y != 0 {
					step = 1
					if e.Scroll.Y < 0 {
						step = -1
					}
				}
				w.top = min(max(0, w.top+step), max(0, len(w.view.Rows)-1))
			}
		}
		if w.ed.Dirty { // autosave a second after the last input
			w.changed = gtx.Now
		}
	}
}

func (w *Window) click(p f32.Point) {
	y := int(p.Y)
	for _, d := range w.rows {
		if y >= d.y && y < d.y+d.h {
			col := int((p.X-float32(w.textX))/d.adv + 0.5)
			w.ed.Click(w.view, d.row, col)
			return
		}
	}
	if len(w.rows) > 0 && y >= w.rows[len(w.rows)-1].y { // below the text: its end
		w.ed.Click(w.view, len(w.view.Rows)-1, 1<<20)
	}
}

var names = map[key.Name]string{
	key.NameReturn: "Enter", key.NameEnter: "Enter", key.NameDeleteBackward: "Backspace",
	key.NameDeleteForward: "Delete", key.NameLeftArrow: "Left", key.NameRightArrow: "Right",
	key.NameUpArrow: "Up", key.NameDownArrow: "Down", key.NameHome: "Home", key.NameEnd: "End",
	key.NamePageUp: "PageUp", key.NamePageDown: "PageDown", key.NameTab: "Tab",
}

func (w *Window) key(gtx layout.Context, tag event.Tag, e key.Event) {
	ctrl := e.Modifiers.Contain(key.ModCtrl) || e.Modifiers.Contain(key.ModCommand)
	k := doc.Key{Ctrl: ctrl, Alt: e.Modifiers.Contain(key.ModAlt), Shift: e.Modifiers.Contain(key.ModShift)}
	if n, ok := names[e.Name]; ok {
		k.Name = n
		w.ed.Key(k)
		return
	}
	if !ctrl {
		return // typed text comes as an EditEvent
	}
	r := []rune(string(e.Name))
	if len(r) != 1 {
		return
	}
	k.Rune = unicode.ToLower(r[0])
	switch {
	case k.Rune == 's' && !k.Shift:
		w.flush()
	case k.Rune == 'w' || k.Rune == 'q':
		w.flush()
		if w.close != nil {
			w.close()
		}
	case k.Rune == 'v':
		gtx.Execute(clipboard.ReadCmd{Tag: tag})
	case k.Rune == 'c' && !k.Shift, k.Rune == 'x' && !k.Shift:
		// No selection: copy the line (or the table row), as Zed does.
		text := w.ed.Doc.Lines[w.ed.Cur.Line].Text
		if t := w.ed.Doc.Lines[w.ed.Cur.Line].Table; t != nil {
			text = strings.Join(t.Rows[w.ed.Cur.Row].Cells, "\t")
		}
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text + "\n"))})
		if k.Rune == 'x' {
			w.ed.Key(doc.Key{Rune: 'k', Ctrl: true, Shift: true})
		}
	default:
		w.ed.Key(k)
	}
}
