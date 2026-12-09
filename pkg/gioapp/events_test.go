package gioapp

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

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
	if p := ev(input.Event{Kind: input.Absolute, X: 30, Y: 20}); p.Kind != pointer.Drag {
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
	if out := tr.events(input.Event{Kind: input.KeyDown, Code: input.ModifierUsage}); out != nil {
		t.Errorf("a modifier alone: %v", out)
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
