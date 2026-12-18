package wm

import (
	"image"
	"testing"

	"godeep/kernel/input"
)

func (m *Manager) rightButton(down bool) {
	m.handle(input.Event{Kind: input.Button, Code: 1, Down: down})
}

// A right click on the empty desktop or a title bar is the desktop's; one
// in a window's content is the window's, which comes to the front first.
func TestRightClick(t *testing.T) {
	m := logic(t, image.Pt(800, 600), image.Point{})
	m.th.TitleH = 20
	var asked []*Window
	m.opt.RightClick = func(w *Window, _ image.Point) bool { asked = append(asked, w); return true }
	a := m.add("a", 1, 100, 100, true)
	a.at = image.Pt(100, 100)
	b := m.add("b", 1, 100, 100, true)
	b.at = image.Pt(400, 100)
	m.setFocus(b)

	m.ptr = image.Pt(700, 500) // nothing there
	m.rightButton(true)
	m.rightButton(false)
	if len(asked) != 1 || asked[0] != nil {
		t.Fatalf("the empty desktop: asked %d times", len(asked))
	}

	m.ptr = a.titleBar().Min.Add(image.Pt(5, 2))
	m.rightButton(true)
	if len(asked) != 2 || asked[1] != a || m.focus != a {
		t.Fatalf("a's title bar: asked %d times, focus on a: %v", len(asked), m.focus == a)
	}

	m.setFocus(b)
	m.ptr = a.content().Min.Add(image.Pt(10, 10))
	m.rightButton(true)
	if len(asked) != 2 {
		t.Error("a click in a window's content went to the desktop")
	}
	if m.focus != a {
		t.Error("a right click in a window didn't bring it forward")
	}
	select {
	case e := <-a.events:
		if e.Kind != input.Button || e.Code != 1 || !e.Down {
			t.Errorf("the window got %+v", e)
		}
	default:
		t.Error("the window didn't get its right click")
	}
}

// A right click's menu opens with its corner at the pointer, and moves in
// where it wouldn't fit, never under the bar.
func TestMenuHere(t *testing.T) {
	m := deskScene(t, image.Pt(1728, 1117), 1)
	items := []MenuItem{{Label: "New Terminal"}, {Label: "Open Files"}, {Rule: true}, {Label: "Settings…"}}
	for _, at := range []image.Point{{300, 300}, {1720, 300}, {300, 1110}, {1720, 1110}, {0, 0}} {
		l := &menuList{Menu: Menu{Items: items, Here: true, At: at, Sel: -1}}
		box, field, shown := l.place(m)
		if !box.In(image.Rectangle{Max: m.size}) || box.Min.Y < m.barHeight() {
			t.Errorf("at %v: box %v is off the screen or under the bar", at, box)
		}
		if !field.Empty() {
			t.Errorf("at %v: a right click's menu has a field to type in", at)
		}
		if len(shown) != len(items) {
			t.Errorf("at %v: %d of %d items", at, len(shown), len(items))
		}
		if at == (image.Point{300, 300}) && box.Min != at {
			t.Errorf("with room it opens at the pointer: %v, not %v", box.Min, at)
		}
		if box.Dx() > 600 {
			t.Errorf("at %v: %d wide, as big as a centered menu", at, box.Dx())
		}
	}
}
