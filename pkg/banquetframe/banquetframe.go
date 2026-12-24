// Package banquetframe is the frame every godeep app window wears, so
// Gomium, Notes, the shell and the rest look and work alike:
//
//	┌──────────────────────────────────────────────────────────────┐
//	│ ≡ ← →  [ the Banquet bar: an address, a command, a search ] ⓘ │  bar
//	├────────────┬─────────────────────────────────────────────────┤
//	│ Title      │                                                 │
//	│ SECTION  3 │                 the app's content               │
//	│ ▌row       │                                                 │
//	│  row       │                                                 │
//	├────────────┴─────────────────────────────────────────────────┤
//	│ status                                                status │  status line
//	└──────────────────────────────────────────────────────────────┘
//
// The Banquet bar is one field that takes what the app takes: Gomium an
// address or a Banquet URL, Notes a search, the shell a command. As in
// Banquet (github.com/darianmavgo/banquet, standards/), the bar always
// shows the canonical address of what is on screen: the app sets Address,
// the bar shows it whenever the person isn't editing it, and Esc puts it
// back. An app's addresses follow Banquet's grammar where they can:
// `notes/` a collection, `notes/ID` one item, `notes?word` a search. Tool
// buttons sit on either side of it and a pill shows the app's meta (rows
// and time, a count). The navigator lists sections and selectable rows.
//
// It is drawn to match godeep's native Linux window (linux-app/src/Main.qml):
// the same surfaces (#0e0e10 content, #141417 navigator), the accent at 18%
// behind the selected row, 4 dp corners, so a window drawn by godeep and
// one drawn by Qt read as the same app.
//
// The app owns its state; a Frame owns only its widgets. Every frame the
// app sets the fields, calls Update and acts on the Events, then calls
// Layout with its content. One goroutine, the window's, uses a Frame.
//
// Keys: Ctrl+L puts the caret in the bar (selecting what is there),
// Enter submits it, Esc leaves it and puts the address back (and is an
// Escape event), Ctrl+\ shows or hides the navigator, Alt+Up / Alt+Down
// pick the previous or next row. The navigator's filter field narrows its
// rows as you type.
package banquetframe

import (
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// Sizes.
const (
	BarH    = unit.Dp(44)
	StatusH = unit.Dp(24)
	NavW    = unit.Dp(220)
	rowH    = unit.Dp(28)
	rowH2   = unit.Dp(44) // a row with a detail line
	btnH    = unit.Dp(28)
)

// Theme is the frame's colours and fonts.
type Theme struct {
	Bg, Side, Raised, Hover, Rule color.NRGBA
	Ink, Dim, Accent, OnAccent    color.NRGBA
	Radius                        unit.Dp
	Sans, Mono                    font.Font
}

// RGB is a colour from 0xRRGGBB.
func RGB(c uint32) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
}

// Linux is the native Linux window's look, with Omarchy's default accent.
func Linux() Theme {
	return Theme{
		Bg: RGB(0x0e0e10), Side: RGB(0x141417), Raised: RGB(0x17171b),
		Hover: RGB(0x1d1d22), Rule: RGB(0x24242a),
		Ink: RGB(0xe8e8ea), Dim: RGB(0x8b8b92),
		Accent: RGB(0xffd60a), OnAccent: RGB(0x111111),
		Radius: 4,
		Sans:   font.Font{Typeface: "Go"}, Mono: font.Font{Typeface: "Go Mono"},
	}
}

// WithAccent is t with another accent (the desktop theme's).
func (t Theme) WithAccent(c color.NRGBA) Theme {
	t.Accent = c
	if int(c.R)*299+int(c.G)*587+int(c.B)*114 < 128*1000 {
		t.OnAccent = RGB(0xffffff)
	} else {
		t.OnAccent = RGB(0x111111)
	}
	return t
}

// Item is one navigator row, or a section header when Section is set.
type Item struct {
	Section string // a header: shown in capitals, with Count on the right
	Label   string
	Detail  string // a second, dim line (a preview, a path)
	Count   string // right-aligned, dim
	Key     string // what a Pick event carries; rows without one can't be picked
	Active  bool
}

// Button is a tool button in the bar. A one-rune Label is drawn as a
// square glyph button, a longer one as a word.
type Button struct {
	Key, Label string
	Shortcut   string // "Ctrl+N": the key that presses it too ("" : none)
	On         bool   // shown pressed (a toggle that is on)
	Disabled   bool
}

// Kind is what happened.
type Kind int

const (
	Submit Kind = iota // Enter in the bar: Text
	Change             // the bar's text changed: Text
	Pick               // a navigator row: Key
	Press              // a button: Key
	Escape             // Esc
)

func (k Kind) String() string {
	return [...]string{"submit", "change", "pick", "press", "escape"}[k]
}

// Event is one thing the person did.
type Event struct {
	Kind Kind
	Key  string // Pick, Press
	Text string // Submit, Change
}

// Model is what the app shows in the frame. It is the same for every
// renderer: Frame draws it with Gio in godeep's desktop, and View sends it
// to a native window (the Linux app's Qt) through pkg/uiview.
type Model struct {
	Title       string // over the navigator
	Address     string // the canonical address of what is shown
	Placeholder string // the bar's hint
	NavHint     string // the navigator filter's hint ("" : "Filter")
	Meta        string // the pill right of the bar
	Loading     bool   // a hairline under the bar grows while true
	Nav         []Item
	Leading     []Button // left of the bar, after the navigator toggle
	Trailing    []Button // right of the meta pill
	Status      string
	StatusRight string
	HideNav     bool
}

// Frame draws a Model with Gio: the app sets the Model's fields each
// frame, and the Frame keeps the widgets' state.
type Frame struct {
	Model
	Theme Theme

	// SafeTop is the band at the top of the window the bar keeps its
	// controls out of: the notch's rows (SafeTop, WatchSafeTop in
	// notch.go). The bar's colour fills it.
	SafeTop unit.Dp

	// Bar is the Banquet bar's editor: SetText to show an address, Text
	// to read it.
	Bar widget.Editor

	th        *material.Theme
	navToggle widget.Clickable
	navList   widget.List
	navFilter widget.Editor
	shown     []Item // Nav less what the filter hides, as last laid out
	clicks    map[string]*widget.Clickable
	started   time.Time
}

// New makes a frame drawing text with th's shaper.
func New(th *material.Theme) *Frame {
	f := &Frame{Theme: Linux(), th: th, clicks: map[string]*widget.Clickable{}}
	f.Bar.SingleLine, f.Bar.Submit = true, true
	f.navFilter.SingleLine = true
	f.navList.Axis = layout.Vertical
	return f
}

func (f *Frame) click(key string) *widget.Clickable {
	c := f.clicks[key]
	if c == nil {
		c = new(widget.Clickable)
		f.clicks[key] = c
	}
	return c
}

// FocusBar puts the caret in the bar with its text selected.
func (f *Frame) FocusBar(gtx layout.Context) {
	gtx.Execute(key.FocusCmd{Tag: &f.Bar})
	f.Bar.SetCaret(f.Bar.Len(), 0)
}

// Update returns what the person did since the last frame. Call it
// first in a frame, on the frame's whole area, before Layout.
func (f *Frame) Update(gtx layout.Context) []Event {
	var evs []Event
	event.Op(gtx.Ops, f)
	editing := gtx.Focused(&f.Bar)
	if !editing && f.Bar.Text() != f.Address {
		f.Bar.SetText(f.Address)
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: "L", Required: key.ModShortcut},
			key.Filter{Name: "\\", Required: key.ModShortcut},
			key.Filter{Name: key.NameUpArrow, Required: key.ModAlt},
			key.Filter{Name: key.NameDownArrow, Required: key.ModAlt},
			key.Filter{Name: key.NameEscape},
		)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case "L":
			f.FocusBar(gtx)
		case "\\":
			f.HideNav = !f.HideNav
		case key.NameUpArrow, key.NameDownArrow:
			d := 1
			if e.Name == key.NameUpArrow {
				d = -1
			}
			shown := Filter(f.Nav, f.navFilter.Text())
			if i := Neighbor(shown, d); i >= 0 {
				f.reveal(i)
				evs = append(evs, Event{Kind: Pick, Key: shown[i].Key})
			}
		case key.NameEscape:
			if gtx.Focused(&f.Bar) || gtx.Focused(&f.navFilter) {
				gtx.Execute(key.FocusCmd{Tag: nil})
				f.Bar.SetText(f.Address)
				editing = false
			}
			evs = append(evs, Event{Kind: Escape})
		}
	}
	for {
		ev, ok := f.Bar.Update(gtx)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case widget.SubmitEvent:
			evs = append(evs, Event{Kind: Submit, Text: e.Text})
		case widget.ChangeEvent:
			if editing { // not the address being put back
				evs = append(evs, Event{Kind: Change, Text: f.Bar.Text()})
			}
		}
	}
	for {
		if _, ok := f.navFilter.Update(gtx); !ok {
			break
		}
	}
	for _, b := range append(append([]Button(nil), f.Leading...), f.Trailing...) {
		name, ok := shortcutKey(b.Shortcut)
		if !ok || b.Disabled {
			continue
		}
		for {
			ev, ok := gtx.Event(key.Filter{Name: name, Required: key.ModShortcut})
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				evs = append(evs, Event{Kind: Press, Key: b.Key})
			}
		}
	}
	if f.navToggle.Clicked(gtx) {
		f.HideNav = !f.HideNav
	}
	for _, b := range append(append([]Button(nil), f.Leading...), f.Trailing...) {
		if f.click("b:"+b.Key).Clicked(gtx) && !b.Disabled {
			evs = append(evs, Event{Kind: Press, Key: b.Key})
		}
	}
	for _, it := range f.Nav {
		if it.Section == "" && it.Key != "" && f.click("n:"+it.Key).Clicked(gtx) {
			evs = append(evs, Event{Kind: Pick, Key: it.Key})
		}
	}
	return evs
}

// shortcutKey is the key of a "Ctrl+X" shortcut (Ctrl is the
// platform's shortcut modifier, ⌘ on a Mac).
func shortcutKey(s string) (key.Name, bool) {
	k, ok := strings.CutPrefix(s, "Ctrl+")
	if !ok || k == "" {
		return "", false
	}
	return key.Name(strings.ToUpper(k)), true
}

// Filter is items less the rows whose label and detail don't contain q
// (any case), and less the sections left with no rows.
func Filter(items []Item, q string) []Item {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return items
	}
	var out []Item
	for _, it := range items {
		if it.Section != "" || strings.Contains(strings.ToLower(it.Label+"\n"+it.Detail), q) {
			out = append(out, it)
		}
	}
	// drop the sections left with nothing under them
	var kept []Item
	for i, it := range out {
		if it.Section != "" && (i+1 == len(out) || out[i+1].Section != "") {
			continue
		}
		kept = append(kept, it)
	}
	return kept
}

// Neighbor is the index of the pickable row d rows (±1) from the active
// one in items, or the first (last) pickable row when none is active; -1
// when there is none to go to.
func Neighbor(items []Item, d int) int {
	cur := -1
	for i, it := range items {
		if it.Active && it.Section == "" {
			cur = i
			break
		}
	}
	pickable := func(i int) bool { return items[i].Section == "" && items[i].Key != "" }
	if cur < 0 {
		if d > 0 {
			for i := range items {
				if pickable(i) {
					return i
				}
			}
		} else {
			for i := len(items) - 1; i >= 0; i-- {
				if pickable(i) {
					return i
				}
			}
		}
		return -1
	}
	for i := cur + d; i >= 0 && i < len(items); i += d {
		if pickable(i) {
			return i
		}
	}
	return -1
}

// reveal scrolls the navigator so row i shows.
func (f *Frame) reveal(i int) {
	p := &f.navList.Position
	if i < p.First || (p.Count > 0 && i >= p.First+p.Count-1) {
		p.First, p.Offset = max(0, i-2), 0
	}
}

// Layout draws the frame around content, which gets the space left.
func (f *Frame) Layout(gtx layout.Context, content layout.Widget) layout.Dimensions {
	if f.Loading && f.started.IsZero() {
		f.started = gtx.Now
	} else if !f.Loading {
		f.started = time.Time{}
	}
	f.prune()
	fill(gtx, f.Theme.Bg, gtx.Constraints.Max)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(f.bar),
		layout.Rigid(f.progress),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if f.HideNav {
						return layout.Dimensions{}
					}
					return f.navigator(gtx)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = gtx.Constraints.Max
					defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
					content(gtx)
					return layout.Dimensions{Size: gtx.Constraints.Max}
				}),
			)
		}),
		layout.Rigid(f.status),
	)
}

// prune drops the clickables of rows and buttons that are gone.
func (f *Frame) prune() {
	if len(f.clicks) <= 2*(len(f.Nav)+len(f.Leading)+len(f.Trailing))+16 {
		return
	}
	keep := map[string]bool{}
	for _, it := range f.Nav {
		keep["n:"+it.Key] = true
	}
	for _, b := range append(append([]Button(nil), f.Leading...), f.Trailing...) {
		keep["b:"+b.Key] = true
	}
	for k := range f.clicks {
		if !keep[k] {
			delete(f.clicks, k)
		}
	}
}

// ---- the Banquet bar

func (f *Frame) bar(gtx layout.Context) layout.Dimensions {
	t := &f.Theme
	safe := gtx.Dp(f.SafeTop)
	h := gtx.Dp(BarH) + safe
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
	fill(gtx, t.Side, gtx.Constraints.Max)
	fillAt(gtx, t.Rule, image.Rect(0, h-1, gtx.Constraints.Max.X, h))
	return layout.Inset{Left: 8, Right: 10, Top: 8 + f.SafeTop, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		var kids []layout.FlexChild
		kids = append(kids, layout.Rigid(f.button(&f.navToggle, Button{Label: "≡", On: !f.HideNav})))
		for _, b := range f.Leading {
			kids = append(kids, layout.Rigid(gap(2)), layout.Rigid(f.button(f.click("b:"+b.Key), b)))
		}
		kids = append(kids, layout.Rigid(gap(8)), layout.Flexed(1, f.field))
		if f.Meta != "" {
			kids = append(kids, layout.Rigid(gap(8)), layout.Rigid(f.pill))
		}
		for i, b := range f.Trailing {
			g := unit.Dp(2)
			if i == 0 {
				g = 8
			}
			kids = append(kids, layout.Rigid(gap(g)), layout.Rigid(f.button(f.click("b:"+b.Key), b)))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
	})
}

func (f *Frame) button(c *widget.Clickable, b Button) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		t := &f.Theme
		glyph := len([]rune(b.Label)) == 1
		return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			h := gtx.Dp(btnH)
			col := t.Dim
			if b.On {
				col = t.Ink
			}
			if b.Disabled {
				col = withAlpha(t.Dim, 0x60)
			}
			size := unit.Sp(13)
			if glyph {
				size = 16
			}
			m := op.Record(gtx.Ops)
			lgtx := gtx
			lgtx.Constraints.Min = image.Point{}
			d := f.label(lgtx, b.Label, t.Sans, size, col, font.Medium, 1)
			call := m.Stop()
			w := d.Size.X + gtx.Dp(20)
			if glyph {
				w = h
			}
			sz := image.Pt(w, h)
			switch {
			case b.On:
				rounded(gtx, sz, gtx.Dp(t.Radius), withAlpha(t.Accent, 0x2e))
			case c.Hovered() && !b.Disabled:
				rounded(gtx, sz, gtx.Dp(t.Radius), t.Hover)
			}
			off := op.Offset(image.Pt((w-d.Size.X)/2, (h-d.Size.Y)/2)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			off.Pop()
			return layout.Dimensions{Size: sz}
		})
	}
}

// field is the bar's text field.
func (f *Frame) field(gtx layout.Context) layout.Dimensions {
	t := &f.Theme
	sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(btnH))
	r := gtx.Dp(t.Radius)
	border := t.Rule
	if gtx.Focused(&f.Bar) {
		border = t.Accent
	}
	rounded(gtx, sz, r, border)
	inner := op.Offset(image.Pt(1, 1)).Push(gtx.Ops)
	rounded(gtx, sz.Sub(image.Pt(2, 2)), max(0, r-1), t.Raised)
	inner.Pop()
	gtx.Constraints = layout.Exact(sz)
	return layout.Inset{Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return vcenter(gtx, func(gtx layout.Context) layout.Dimensions {
			e := material.Editor(f.th, &f.Bar, f.Placeholder)
			e.Font, e.TextSize = t.Mono, 13
			e.Color, e.HintColor, e.SelectionColor = t.Ink, t.Dim, withAlpha(t.Accent, 0x50)
			return e.Layout(gtx)
		})
	})
}

func (f *Frame) pill(gtx layout.Context) layout.Dimensions {
	t := &f.Theme
	m := op.Record(gtx.Ops)
	d := layout.Inset{Left: 8, Right: 8, Top: 5, Bottom: 5}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return f.label(gtx, f.Meta, t.Mono, 11.5, t.Accent, font.Normal, 1)
	})
	call := m.Stop()
	r := gtx.Dp(t.Radius)
	rounded(gtx, d.Size, r, t.Rule)
	o := op.Offset(image.Pt(1, 1)).Push(gtx.Ops)
	rounded(gtx, d.Size.Sub(image.Pt(2, 2)), max(0, r-1), t.Raised)
	o.Pop()
	call.Add(gtx.Ops)
	return d
}

// progress is a hairline under the bar that grows while loading.
func (f *Frame) progress(gtx layout.Context) layout.Dimensions {
	if !f.Loading {
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 0)}
	}
	h := gtx.Dp(2)
	frac := 1 - 1/(1+gtx.Now.Sub(f.started).Seconds())
	fill(gtx, f.Theme.Accent, image.Pt(int(float64(gtx.Constraints.Max.X)*frac), h))
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(100 * time.Millisecond)})
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, h)}
}

// ---- the navigator

func (f *Frame) navigator(gtx layout.Context) layout.Dimensions {
	t := &f.Theme
	w := gtx.Dp(NavW)
	sz := image.Pt(w, gtx.Constraints.Max.Y)
	gtx.Constraints = layout.Exact(sz)
	fill(gtx, t.Side, sz)
	fillAt(gtx, t.Rule, image.Rect(w-1, 0, w, sz.Y))
	gtx.Constraints = layout.Exact(image.Pt(w-1, sz.Y))
	layout.Inset{Left: 8, Right: 8, Top: 10, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if f.Title == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Left: 4, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return f.label(gtx, f.Title, t.Sans, 18, t.Ink, font.Bold, 1)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if len(f.Nav) == 0 {
					return layout.Dimensions{}
				}
				return layout.Inset{Bottom: 6}.Layout(gtx, f.filterField)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				f.shown = Filter(f.Nav, f.navFilter.Text())
				ls := material.List(f.th, &f.navList)
				ls.AnchorStrategy = material.Overlay
				return ls.Layout(gtx, len(f.shown), func(gtx layout.Context, i int) layout.Dimensions {
					it := f.shown[i]
					if it.Section != "" {
						return f.section(gtx, it, i > 0)
					}
					return f.row(gtx, it)
				})
			}),
		)
	})
	return layout.Dimensions{Size: sz}
}

// filterField narrows the navigator's rows.
func (f *Frame) filterField(gtx layout.Context) layout.Dimensions {
	t := &f.Theme
	sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(26))
	r := gtx.Dp(t.Radius)
	border := t.Rule
	if gtx.Focused(&f.navFilter) {
		border = t.Accent
	}
	rounded(gtx, sz, r, border)
	o := op.Offset(image.Pt(1, 1)).Push(gtx.Ops)
	rounded(gtx, sz.Sub(image.Pt(2, 2)), max(0, r-1), t.Bg)
	o.Pop()
	gtx.Constraints = layout.Exact(sz)
	hint := f.NavHint
	if hint == "" {
		hint = "Filter"
	}
	return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return vcenter(gtx, func(gtx layout.Context) layout.Dimensions {
			e := material.Editor(f.th, &f.navFilter, hint)
			e.Font, e.TextSize = t.Sans, 12
			e.Color, e.HintColor, e.SelectionColor = t.Ink, t.Dim, withAlpha(t.Accent, 0x50)
			return e.Layout(gtx)
		})
	})
}

func (f *Frame) section(gtx layout.Context, it Item, gapAbove bool) layout.Dimensions {
	t := &f.Theme
	top := unit.Dp(4)
	if gapAbove {
		top = 14
	}
	return layout.Inset{Top: top, Bottom: 4, Left: 6, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				d := f.label(gtx, upper(it.Section), t.Sans, 11, t.Dim, font.Bold, 1)
				d.Size.X = gtx.Constraints.Max.X
				return d
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return f.label(gtx, it.Count, t.Mono, 11, t.Dim, font.Normal, 1)
			}),
		)
	})
}

func (f *Frame) row(gtx layout.Context, it Item) layout.Dimensions {
	t := &f.Theme
	body := func(gtx layout.Context, hovered bool) layout.Dimensions {
		h := rowH
		if it.Detail != "" {
			h = rowH2
		}
		sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(h))
		r := gtx.Dp(t.Radius)
		switch {
		case it.Active:
			rounded(gtx, sz, r, withAlpha(t.Accent, 0x2e))
			fillAt(gtx, t.Accent, image.Rect(0, gtx.Dp(6), gtx.Dp(3), sz.Y-gtx.Dp(6)))
		case hovered:
			rounded(gtx, sz, r, t.Hover)
		}
		gtx.Constraints = layout.Exact(sz)
		return layout.Inset{Left: 10, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
					return vcenter(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								wt := font.Normal
								if it.Active {
									wt = font.SemiBold
								}
								return f.label(gtx, it.Label, t.Sans, 13, t.Ink, wt, 1)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if it.Detail == "" {
									return layout.Dimensions{}
								}
								return layout.Inset{Top: 2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return f.label(gtx, it.Detail, t.Sans, 11.5, t.Dim, font.Normal, 1)
								})
							}),
						)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if it.Count == "" {
						return layout.Dimensions{}
					}
					return layout.Inset{Left: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						bg, fg := t.Raised, t.Dim
						if it.Active {
							bg, fg = t.Accent, t.OnAccent
						}
						gtx.Constraints.Min = image.Point{}
						m := op.Record(gtx.Ops)
						d := layout.Inset{Left: 5, Right: 5, Top: 1, Bottom: 1}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return f.label(gtx, it.Count, t.Mono, 10.5, fg, font.Normal, 1)
						})
						call := m.Stop()
						rounded(gtx, d.Size, gtx.Dp(3), bg)
						call.Add(gtx.Ops)
						return d
					})
				}),
			)
		})
	}
	if it.Key == "" {
		return body(gtx, false)
	}
	c := f.click("n:" + it.Key)
	return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return body(gtx, c.Hovered()) })
}

// ---- the status line

func (f *Frame) status(gtx layout.Context) layout.Dimensions {
	t := &f.Theme
	h := gtx.Dp(StatusH)
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
	fill(gtx, t.Side, gtx.Constraints.Max)
	fillAt(gtx, t.Rule, image.Rect(0, 0, gtx.Constraints.Max.X, 1))
	return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
				return vcenter(gtx, func(gtx layout.Context) layout.Dimensions {
					return f.label(gtx, f.Status, t.Sans, 12, t.Dim, font.Normal, 1)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
				return vcenter(gtx, func(gtx layout.Context) layout.Dimensions {
					return f.label(gtx, f.StatusRight, t.Mono, 11.5, t.Dim, font.Normal, 1)
				})
			}),
		)
	})
}

// ---- drawing

// Label draws s in the frame's theme: apps use it so their content
// matches the frame.
func (f *Frame) Label(gtx layout.Context, s string, size unit.Sp, col color.NRGBA, wt font.Weight) layout.Dimensions {
	return f.label(gtx, s, f.Theme.Sans, size, col, wt, 0)
}

func (f *Frame) label(gtx layout.Context, s string, fnt font.Font, size unit.Sp, col color.NRGBA, wt font.Weight, lines int) layout.Dimensions {
	if s == "" {
		return layout.Dimensions{}
	}
	l := material.Label(f.th, size, s)
	fnt.Weight = wt
	l.Font, l.Color, l.MaxLines = fnt, col, lines
	l.Alignment = text.Start
	return l.Layout(gtx)
}

func upper(s string) string {
	b := []rune(s)
	for i, r := range b {
		if r >= 'a' && r <= 'z' {
			b[i] = r - 32
		}
	}
	return string(b)
}

// vcenter lays w out at its own height, centred in the height there is,
// and takes all of that height (layout.W keeps the minimum height, which
// puts text at the top).
func vcenter(gtx layout.Context, w layout.Widget) layout.Dimensions {
	h := gtx.Constraints.Max.Y
	cgtx := gtx
	cgtx.Constraints.Min = image.Point{}
	m := op.Record(gtx.Ops)
	d := w(cgtx)
	call := m.Stop()
	off := op.Offset(image.Pt(0, (h-d.Size.Y)/2)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return layout.Dimensions{Size: image.Pt(max(d.Size.X, gtx.Constraints.Min.X), h), Baseline: d.Baseline}
}

func gap(dp unit.Dp) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(gtx.Dp(dp), 0)}
	}
}

func fill(gtx layout.Context, c color.NRGBA, sz image.Point) {
	fillAt(gtx, c, image.Rectangle{Max: sz})
}

func fillAt(gtx layout.Context, c color.NRGBA, r image.Rectangle) {
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

func rounded(gtx layout.Context, sz image.Point, r int, c color.NRGBA) {
	defer clip.UniformRRect(image.Rectangle{Max: sz}, r).Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

func withAlpha(c color.NRGBA, a uint8) color.NRGBA {
	c.A = a
	return c
}
