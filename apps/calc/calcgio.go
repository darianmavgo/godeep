package calc

import (
	"image"
	"image/color"
	"strings"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/style"
	"godeep/pkg/panel"
)

// GioOptions connects the calculator GioApp to the host window lifecycle.
type GioOptions struct {
	Close func()
}

// HistoryEntry records one completed calculation in the Gio calculator.
type HistoryEntry struct {
	Expr   string
	Result string
}

var keypadRows = [][]string{
	{"C", "⌫", "(", ")", "%", "/"},
	{"sqrt", "7", "8", "9", "*", "^"},
	{"sin", "4", "5", "6", "-", "pi"},
	{"cos", "1", "2", "3", "+", "e"},
	{"tan", "0", ".", "abs", "ln", "="},
}

// GioApp is a dark-themed Gio desktop calculator with expression input,
// scientific keypad, live result preview, and clickable calculation history.
type GioApp struct {
	th   *material.Theme
	opts GioOptions

	ed      widget.Editor
	result  string
	errText string
	lastAns float64
	history []HistoryEntry

	histList widget.List
	histBtns []widget.Clickable
	keyBtns  [5][6]widget.Clickable

	focusInput bool
}

// NewGioApp creates a new Gio desktop calculator window.
func NewGioApp(th *material.Theme, opts GioOptions) *GioApp {
	a := &GioApp{
		th:         th,
		opts:       opts,
		result:     "0",
		focusInput: true,
	}
	a.ed.SingleLine = true
	a.ed.Submit = true
	a.histList.Axis = layout.Vertical
	return a
}

// SetExpr sets the current expression text and updates the live preview.
func (a *GioApp) SetExpr(expr string) {
	a.ed.SetText(expr)
	a.updatePreview()
}

// Expr returns the current expression text.
func (a *GioApp) Expr() string {
	return a.ed.Text()
}

// Result returns the formatted current or last evaluated result.
func (a *GioApp) Result() string {
	return a.result
}

// ErrText returns the current error message, if any.
func (a *GioApp) ErrText() string {
	return a.errText
}

// History returns a copy of the calculation history (oldest to newest).
func (a *GioApp) History() []HistoryEntry {
	out := make([]HistoryEntry, len(a.history))
	copy(out, a.history)
	return out
}

// Clear resets the expression input and error message.
func (a *GioApp) Clear() {
	a.ed.SetText("")
	a.result = "0"
	a.errText = ""
}

// Backspace removes the last rune from the expression input.
func (a *GioApp) Backspace() {
	s := a.ed.Text()
	if s == "" {
		return
	}
	_, sz := utf8.DecodeLastRuneInString(s)
	a.ed.SetText(s[:len(s)-sz])
	a.updatePreview()
}

// Evaluate evaluates the current expression, records it in history on success,
// and replaces the expression with the formatted result so chaining works.
func (a *GioApp) Evaluate() bool {
	expr := strings.TrimSpace(a.ed.Text())
	if expr == "" {
		return false
	}
	v, err := EvalWithVars(expr, map[string]float64{"ans": a.lastAns})
	if err != nil {
		a.errText = err.Error()
		return false
	}
	formatted := FormatResult(v)
	a.lastAns = v
	a.result = formatted
	a.errText = ""
	a.history = append(a.history, HistoryEntry{Expr: expr, Result: formatted})
	if len(a.history) > 100 {
		a.history = a.history[len(a.history)-100:]
	}
	a.ed.SetText(formatted)
	a.ed.SetCaret(utf8.RuneCountInString(formatted), utf8.RuneCountInString(formatted))
	return true
}

// PressKey handles a calculator keypad button press by its label.
func (a *GioApp) PressKey(label string) {
	switch label {
	case "C":
		a.Clear()
	case "⌫":
		a.Backspace()
	case "=":
		a.Evaluate()
	case "sqrt", "sin", "cos", "tan", "log", "ln", "abs":
		a.appendText(label + "(")
	default:
		a.appendText(label)
	}
}

func (a *GioApp) appendText(tok string) {
	s := a.ed.Text() + tok
	a.ed.SetText(s)
	n := utf8.RuneCountInString(s)
	a.ed.SetCaret(n, n)
	a.updatePreview()
}

func (a *GioApp) updatePreview() {
	expr := strings.TrimSpace(a.ed.Text())
	if expr == "" {
		a.result = "0"
		a.errText = ""
		return
	}
	v, err := EvalWithVars(expr, map[string]float64{"ans": a.lastAns})
	if err != nil {
		a.errText = ""
		return
	}
	a.result = FormatResult(v)
	a.errText = ""
}

// Layout draws one frame of the Gio calculator window.
func (a *GioApp) Layout(gtx layout.Context) layout.Dimensions {
	if a.handleKeys(gtx) {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}

	// Drain editor events (typing / Enter submit).
	for {
		ev, ok := a.ed.Update(gtx)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.SubmitEvent:
			a.Evaluate()
		case widget.ChangeEvent:
			a.updatePreview()
		}
	}

	// Drain keypad clicks.
	for r := range keypadRows {
		for c, label := range keypadRows[r] {
			if a.keyBtns[r][c].Clicked(gtx) {
				a.PressKey(label)
				a.focusInput = true
			}
		}
	}

	// Drain history row clicks (newest first).
	for len(a.histBtns) < len(a.history) {
		a.histBtns = append(a.histBtns, widget.Clickable{})
	}
	for i := range a.history {
		if a.histBtns[i].Clicked(gtx) {
			idx := len(a.history) - 1 - i
			a.SetExpr(a.history[idx].Expr)
			a.focusInput = true
		}
	}

	if a.focusInput {
		a.focusInput = false
		gtx.Execute(key.FocusCmd{Tag: &a.ed})
	}

	look := panel.Look(a.th)
	paint.Fill(gtx.Ops, look.Page)

	return layout.Inset{Top: 10, Bottom: 10, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			// History panel (top).
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return a.layoutHistory(gtx, look)
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return calcHrule(gtx, look.Edge)
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			// Expression input & live result.
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.layoutDisplay(gtx, look)
			}),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			// Scientific + numeric keypad grid.
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.layoutKeypad(gtx, look)
			}),
		)
	})
}

func (a *GioApp) handleKeys(gtx layout.Context) (closed bool) {
	event.Op(gtx.Ops, a)
	filters := []event.Filter{
		key.Filter{Name: key.NameEscape},
		key.Filter{Focus: &a.ed, Name: key.NameEscape},
		key.Filter{Name: "W", Required: key.ModShortcut},
		key.Filter{Name: "W", Required: key.ModCtrl},
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		switch ke.Name {
		case key.NameEscape:
			a.Clear()
		case "W":
			if (ke.Modifiers.Contain(key.ModShortcut) || ke.Modifiers.Contain(key.ModCtrl)) && a.opts.Close != nil {
				a.opts.Close()
				return true
			}
		}
	}
	return false
}

func (a *GioApp) layoutHistory(gtx layout.Context, look style.Look) layout.Dimensions {
	if len(a.history) == 0 {
		return layout.Center.Layout(gtx, panel.Line(a.th, 12, "Type an expression or click keys · Enter to evaluate · Esc to clear", look.Muted))
	}
	return material.List(a.th, &a.histList).Layout(gtx, len(a.history), func(gtx layout.Context, i int) layout.Dimensions {
		entry := a.history[len(a.history)-1-i]
		return panel.Row(gtx, a.th, &a.histBtns[i], false, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, panel.Line(a.th, 12, entry.Expr, look.Muted)),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := material.Label(a.th, 13, "= "+entry.Result)
					l.Color = look.Accent
					l.Font.Weight = font.Bold
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
			)
		})
	})
}

func (a *GioApp) layoutDisplay(gtx layout.Context, look style.Look) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			ed := material.Editor(a.th, &a.ed, "0")
			ed.TextSize = unit.Sp(18)
			ed.Color = look.Text
			ed.HintColor = look.Muted
			return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, ed.Layout)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			txt := "= " + a.result
			col := style.Good
			if a.errText != "" {
				txt = a.errText
				col = style.Bad
			}
			l := material.Label(a.th, 15, txt)
			l.Color = col
			l.Font.Weight = font.Bold
			l.MaxLines = 1
			return l.Layout(gtx)
		}),
	)
}

func (a *GioApp) layoutKeypad(gtx layout.Context, look style.Look) layout.Dimensions {
	children := make([]layout.FlexChild, 0, len(keypadRows)*2)
	for r := range keypadRows {
		rowIdx := r
		if rowIdx > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Height: 6}.Layout))
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			cols := make([]layout.FlexChild, 0, len(keypadRows[rowIdx])*2)
			for c := range keypadRows[rowIdx] {
				colIdx := c
				label := keypadRows[rowIdx][colIdx]
				if colIdx > 0 {
					cols = append(cols, layout.Rigid(layout.Spacer{Width: 6}.Layout))
				}
				cols = append(cols, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					btn := material.Button(a.th, &a.keyBtns[rowIdx][colIdx], label)
					btn.TextSize = unit.Sp(13)
					btn.Inset = layout.Inset{Top: 8, Bottom: 8, Left: 4, Right: 4}
					switch label {
					case "=":
						btn.Background = look.Accent
						btn.Color = look.Page
					case "C", "⌫":
						btn.Background = style.Mix(style.Bad, look.Side, 0.35)
						btn.Color = look.Text
					case "+", "-", "*", "/", "%", "^":
						btn.Background = style.Mix(look.Accent, look.Side, 0.25)
						btn.Color = look.Text
					default:
						btn.Background = look.Side
						btn.Color = look.Text
					}
					return btn.Layout(gtx)
				}))
			}
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, cols...)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func calcHrule(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	h := max(1, gtx.Dp(1))
	sz := image.Pt(gtx.Constraints.Max.X, h)
	paint.FillShape(gtx.Ops, c, clip.Rect{Max: sz}.Op())
	return layout.Dimensions{Size: sz}
}
