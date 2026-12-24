package gioapp

import (
	"image"
	"slices"
	"testing"

	"gioui.org/f32"
	"gioui.org/font/gofont"
	"gioui.org/io/event"
	giouiinput "gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	giouitext "gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/cap"
	"godeep/kernel/input"
)

func TestPointer(t *testing.T) {
	var tr translator
	tr.scale = 2
	ev := func(e input.Event) pointer.Event {
		t.Helper()
		out := tr.events(e)
		if len(out) != 1 {
			t.Fatalf("%v: %d events", e, len(out))
		}
		return out[0].(pointer.Event)
	}
	if p := ev(input.Event{Kind: input.Absolute, X: 10, Y: 20}); p.Kind != pointer.Move || p.Position != f32.Pt(10, 20) {
		t.Errorf("move %+v", p)
	}
	if p := ev(input.Event{Kind: input.Button, Code: 0, Down: true}); p.Kind != pointer.Press || p.Buttons != pointer.ButtonPrimary || p.Position != f32.Pt(10, 20) {
		t.Errorf("press %+v", p)
	}
	if p := ev(input.Event{Kind: input.Absolute, X: 30, Y: 20}); p.Kind != pointer.Move || p.Buttons != pointer.ButtonPrimary {
		t.Errorf("drag %+v", p)
	}
	if p := ev(input.Event{Kind: input.Button, Code: 0}); p.Kind != pointer.Release || p.Buttons != 0 {
		t.Errorf("release %+v", p)
	}
	if p := ev(input.Event{Kind: input.Wheel, DY: 1}); p.Kind != pointer.Scroll || p.Scroll.Y != -80 {
		t.Errorf("wheel away from the user scrolls up 40dp: %+v", p)
	}
	if out := tr.events(input.Event{Kind: input.Button, Code: 7, Down: true}); out != nil {
		t.Errorf("unknown button: %v", out)
	}
}

func TestKeys(t *testing.T) {
	var tr translator
	get := func(e input.Event) (k []key.Event, text string) {
		for _, x := range tr.events(e) {
			switch x := x.(type) {
			case key.Event:
				k = append(k, x)
			case key.EditEvent:
				text += x.Text
			}
		}
		return
	}
	k, s := get(input.Event{Kind: input.KeyDown, Code: 0x04, Mods: input.ModLShift})
	if len(k) != 1 || k[0].Name != "A" || k[0].Modifiers != key.ModShift || k[0].State != key.Press || s != "A" {
		t.Errorf("shift+a: %+v %q", k, s)
	}
	k, s = get(input.Event{Kind: input.KeyDown, Code: 0x06, Mods: input.ModLGUI})
	if len(k) != 1 || k[0].Name != "C" || k[0].Modifiers != key.ModCommand || s != "" {
		t.Errorf("cmd+c is a shortcut, not text: %+v %q", k, s)
	}
	k, s = get(input.Event{Kind: input.KeyDown, Code: 0x2a})
	if len(k) != 1 || k[0].Name != key.NameDeleteBackward || s != "" {
		t.Errorf("backspace: %+v %q", k, s)
	}
	k, s = get(input.Event{Kind: input.KeyUp, Code: 0x2c})
	if len(k) != 1 || k[0].Name != key.NameSpace || k[0].State != key.Release || s != "" {
		t.Errorf("space up: %+v %q", k, s)
	}
	if _, s = get(input.Event{Kind: input.KeyDown, Code: 0x2c}); s != " " {
		t.Errorf("space types %q", s)
	}
	k, s = get(input.Event{Kind: input.KeyDown, Code: input.ModifierUsage + 1, Mods: input.ModLShift})
	if len(k) != 1 || k[0] != (key.Event{Name: key.NameShift, Modifiers: key.ModShift, State: key.Press}) || s != "" {
		t.Errorf("shift alone: %+v %q", k, s)
	}
	k, s = get(input.Event{Kind: input.KeyUp, Code: input.ModifierUsage + 4})
	if len(k) != 1 || k[0] != (key.Event{Name: key.NameCtrl, State: key.Release}) || s != "" {
		t.Errorf("right control going up: %+v %q", k, s)
	}
	var _ event.Event = key.Event{}
}

func TestToBGRX(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 2, 1))
	copy(src.Pix, []byte{1, 2, 3, 4, 5, 6, 7, 8})
	dst := make([]byte, 8)
	toBGRX(dst, 8, src, src.Rect)
	if want := []byte{3, 2, 1, 0xff, 7, 6, 5, 0xff}; string(dst) != string(want) {
		t.Errorf("%v, want %v", dst, want)
	}
}

func TestEditorTypingOrder(t *testing.T) {
	th := material.NewTheme()
	th.Shaper = giouitext.NewShaper(giouitext.NoSystemFonts(), giouitext.WithCollection(gofont.Collection()))
	var ed widget.Editor
	ed.SingleLine = true
	var router giouiinput.Router
	var ops op.Ops
	var tr translator

	draw := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(400, 100)),
		}
		ed.Update(gtx)
		material.Editor(th, &ed, "").Layout(gtx)
		router.Frame(&ops)
		tr.imeSel = router.EditorState().Selection.Range
	}

	draw()
	// Focus the editor with a click inside it.
	router.Queue(tr.events(input.Event{Kind: input.Absolute, X: 20, Y: 20})...)
	router.Queue(tr.events(input.Event{Kind: input.Button, Code: 0, Down: true})...)
	router.Queue(tr.events(input.Event{Kind: input.Button, Code: 0, Down: false})...)
	draw()

	// HID usages for h, e, l, l, o.
	codes := []uint16{0x0b, 0x08, 0x0f, 0x0f, 0x12}
	for _, code := range codes[:3] {
		router.Queue(tr.events(input.Event{Kind: input.KeyDown, Code: code})...)
		router.Queue(tr.events(input.Event{Kind: input.KeyUp, Code: code})...)
		draw()
	}
	// Remaining letters batched in a single frame.
	for _, code := range codes[3:] {
		router.Queue(tr.events(input.Event{Kind: input.KeyDown, Code: code})...)
		router.Queue(tr.events(input.Event{Kind: input.KeyUp, Code: code})...)
	}
	draw()

	if got := ed.Text(); got != "hello" {
		t.Fatalf("editor text = %q, want %q", got, "hello")
	}
}

func TestEditorClipboardCopyPaste(t *testing.T) {
	th := material.NewTheme()
	th.Shaper = giouitext.NewShaper(giouitext.NoSystemFonts(), giouitext.WithCollection(gofont.Collection()))
	var ed widget.Editor
	ed.SingleLine = true
	var router giouiinput.Router
	var ops op.Ops
	var tr translator
	clip := &cap.MemClipboard{}
	opt := Options{
		ReadClipboard:  clip.Get,
		WriteClipboard: clip.Set,
	}

	draw := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(400, 100)),
		}
		ed.Update(gtx)
		material.Editor(th, &ed, "").Layout(gtx)
		router.Frame(&ops)
		tr.imeSel = router.EditorState().Selection.Range
		handleClipboard(&router, opt)
	}

	draw()
	router.Queue(tr.events(input.Event{Kind: input.Absolute, X: 20, Y: 20})...)
	router.Queue(tr.events(input.Event{Kind: input.Button, Code: 0, Down: true})...)
	router.Queue(tr.events(input.Event{Kind: input.Button, Code: 0, Down: false})...)
	draw()

	shortcutMod := byte(input.ModLGUI)
	if key.ModShortcut == key.ModCtrl {
		shortcutMod = input.ModLCtrl
	}

	// Type "hi", select all (ModShortcut+A), copy (ModShortcut+C), move to end (End), paste (ModShortcut+V).
	for _, code := range []uint16{0x0b, 0x0c} { // 'h', 'i'
		router.Queue(tr.events(input.Event{Kind: input.KeyDown, Code: code})...)
		router.Queue(tr.events(input.Event{Kind: input.KeyUp, Code: code})...)
		draw()
	}
	for _, code := range []uint16{0x04, 0x06} { // A, C
		router.Queue(tr.events(input.Event{Kind: input.KeyDown, Code: code, Mods: shortcutMod})...)
		router.Queue(tr.events(input.Event{Kind: input.KeyUp, Code: code, Mods: shortcutMod})...)
		draw()
	}
	if string(clip.Get()) != "hi" {
		t.Fatalf("clipboard after shortcut+A, shortcut+C = %q, want %q", clip.Get(), "hi")
	}
	router.Queue(tr.events(input.Event{Kind: input.KeyDown, Code: 0x4d})...) // End
	router.Queue(tr.events(input.Event{Kind: input.KeyUp, Code: 0x4d})...)
	draw()
	router.Queue(tr.events(input.Event{Kind: input.KeyDown, Code: 0x19, Mods: shortcutMod})...) // V
	router.Queue(tr.events(input.Event{Kind: input.KeyUp, Code: 0x19, Mods: shortcutMod})...)
	draw()
	draw() // process queued transfer.DataEvent
	if got := ed.Text(); got != "hihi" {
		t.Fatalf("editor text after Cmd+V = %q, want %q", got, "hihi")
	}
}

// TestDragReachesRouter: a press, a move and a release go through Gio's own
// router, which panics on an event it would have made itself.
func TestDragReachesRouter(t *testing.T) {
	var (
		r   giouiinput.Router
		ops op.Ops
		tag bool
		got []pointer.Kind
	)
	tr := translator{scale: 1}
	frame := func() {
		ops.Reset()
		for {
			e, ok := r.Source().Event(pointer.Filter{Target: &tag, Kinds: pointer.Press | pointer.Drag | pointer.Release})
			if !ok {
				break
			}
			if p, ok := e.(pointer.Event); ok {
				got = append(got, p.Kind)
			}
		}
		c := clip.Rect{Max: image.Pt(100, 100)}.Push(&ops)
		event.Op(&ops, &tag)
		c.Pop()
		r.Frame(&ops)
	}
	frame()
	for _, e := range []input.Event{{Kind: input.Absolute, X: 5, Y: 5}, {Kind: input.Button, Down: true},
		{Kind: input.Absolute, X: 30, Y: 30}, {Kind: input.Button}} {
		r.Queue(tr.events(e)...)
		frame()
	}
	if want := []pointer.Kind{pointer.Press, pointer.Drag, pointer.Release}; !slices.Equal(got[max(0, len(got)-3):], want) {
		t.Errorf("the app saw %v, want %v", got, want)
	}
}

// Cmd+L, a click or Home and then letters, all of them waiting when a
// frame was slow: the letters go to where the first of them put the caret.
func TestLettersAfterFocusInOneBatch(t *testing.T) {
	th := material.NewTheme()
	th.Shaper = giouitext.NewShaper(giouitext.NoSystemFonts(), giouitext.WithCollection(gofont.Collection()))
	press := func(code uint16, mods byte) input.Event {
		return input.Event{Kind: input.KeyDown, Code: code, Mods: mods}
	}
	shortcut := byte(input.ModLGUI)
	if key.ModShortcut == key.ModCtrl {
		shortcut = input.ModLCtrl
	}
	h, i := press(0x0b, 0), press(0x0c, 0)
	for _, c := range []struct {
		name  string
		batch []input.Event
		want  string
	}{
		{"Cmd+L", []input.Event{press(0x0f, shortcut), h, i}, "hi"},
		{"click", []input.Event{{Kind: input.Absolute, X: 390, Y: 10}, {Kind: input.Button, Down: true}, {Kind: input.Button}, h, i}, "oldhi"},
		{"Home", []input.Event{press(0x0f, shortcut), press(0x4a, 0), h, i}, "hiold"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var (
				ed     widget.Editor
				router giouiinput.Router
				ops    op.Ops
				tr     translator
			)
			ed.SingleLine = true
			ed.SetText("old")
			draw := func() {
				ops.Reset()
				gtx := layout.Context{Ops: &ops, Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(400, 100))}
				for {
					e, ok := gtx.Event(key.Filter{Name: "L", Required: key.ModShortcut})
					if !ok {
						break
					}
					if e, ok := e.(key.Event); ok && e.State == key.Press {
						gtx.Execute(key.FocusCmd{Tag: &ed})
						ed.SetCaret(ed.Len(), 0)
					}
				}
				material.Editor(th, &ed, "").Layout(gtx)
				router.Frame(&ops)
				tr.imeSel, tr.unseen, tr.caret = router.EditorState().Selection.Range, false, false
			}
			draw()
			for _, e := range c.batch {
				if tr.early(e) {
					draw()
				}
				router.Queue(tr.events(e)...)
			}
			draw()
			if got := ed.Text(); got != c.want {
				t.Errorf("the text is %q, want %q", got, c.want)
			}
		})
	}
}
