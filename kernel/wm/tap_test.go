package wm

import (
	"image"
	"testing"
	"time"

	"godeep/kernel/input"
)

func TestTapToClick(t *testing.T) {
	m := logic(t, image.Pt(800, 600), image.Point{})
	a := m.add("a", 1, 200, 200, true)
	a.at = image.Pt(100, 100)
	b := m.add("b", 1, 200, 200, true)
	b.at = image.Pt(400, 100)
	m.setFocus(b)

	var rightClicks int
	m.opt.RightClick = func(w *Window, _ image.Point) bool {
		rightClicks++
		return true
	}

	t0 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	// 1. Single-finger tap over window a's content focuses a and sends synthetic left click (Down + Up).
	m.ptr = a.content().Min.Add(image.Pt(20, 20))
	m.handle(input.Event{Kind: input.Touch, Code: 0, Down: true, X: 100, Y: 100, Time: t0})
	m.handle(input.Event{Kind: input.Touch, Code: 0, Down: false, X: 102, Y: 103, Time: t0.Add(90 * time.Millisecond)})

	if m.focus != a {
		t.Fatalf("1-finger tap did not focus window a")
	}
	var got []input.Event
	for len(a.events) > 0 {
		got = append(got, <-a.events)
	}
	if len(got) != 2 || got[0].Kind != input.Button || got[0].Code != 0 || !got[0].Down || got[1].Kind != input.Button || got[1].Code != 0 || got[1].Down {
		t.Fatalf("1-finger tap events = %+v, want left ButtonDown + ButtonUp", got)
	}

	// 2. Two-finger tap on empty desktop (< 220ms) triggers synthetic right click.
	m.ptr = image.Pt(700, 500)
	t1 := t0.Add(time.Second)
	m.handle(input.Event{Kind: input.Touch, Code: 0, Down: true, X: 100, Y: 100, Time: t1})
	m.handle(input.Event{Kind: input.Touch, Code: 1, Down: true, X: 140, Y: 100, Time: t1.Add(15 * time.Millisecond)})
	m.handle(input.Event{Kind: input.Touch, Code: 0, Down: false, X: 101, Y: 100, Time: t1.Add(190 * time.Millisecond)})
	m.handle(input.Event{Kind: input.Touch, Code: 1, Down: false, X: 141, Y: 100, Time: t1.Add(205 * time.Millisecond)})
	if rightClicks != 1 {
		t.Fatalf("2-finger tap rightClicks = %d, want 1", rightClicks)
	}

	// 3. Drag (>= 8px movement) does NOT trigger a tap click.
	m.setFocus(b)
	m.ptr = a.content().Min.Add(image.Pt(20, 20))
	t2 := t1.Add(time.Second)
	m.handle(input.Event{Kind: input.Touch, Code: 0, Down: true, X: 100, Y: 100, Time: t2})
	m.handle(input.Event{Kind: input.Touch, Code: 0, Down: true, X: 115, Y: 100, Time: t2.Add(30 * time.Millisecond)})
	m.handle(input.Event{Kind: input.Touch, Code: 0, Down: false, X: 115, Y: 100, Time: t2.Add(70 * time.Millisecond)})
	if m.focus != b {
		t.Fatalf("drag unexpectedly focused window a")
	}
	if len(a.events) != 0 {
		t.Fatalf("drag unexpectedly delivered %d events to window a", len(a.events))
	}

	// 4. Physical / driver-synthesized Button during touch does NOT double-click.
	t3 := t2.Add(time.Second)
	m.ptr = image.Pt(700, 500)
	m.handle(input.Event{Kind: input.Touch, Code: 0, Down: true, X: 100, Y: 100, Time: t3})
	m.handle(input.Event{Kind: input.Touch, Code: 1, Down: true, X: 140, Y: 100, Time: t3.Add(10 * time.Millisecond)})
	m.handle(input.Event{Kind: input.Button, Code: 1, Down: true, Time: t3.Add(40 * time.Millisecond)})
	m.handle(input.Event{Kind: input.Button, Code: 1, Down: false, Time: t3.Add(40 * time.Millisecond)})
	m.handle(input.Event{Kind: input.Touch, Code: 0, Down: false, X: 100, Y: 100, Time: t3.Add(50 * time.Millisecond)})
	m.handle(input.Event{Kind: input.Touch, Code: 1, Down: false, X: 140, Y: 100, Time: t3.Add(50 * time.Millisecond)})
	if rightClicks != 2 {
		t.Fatalf("button during touch produced %d rightClicks, want 2 (no duplicate)", rightClicks)
	}

	// 5. Disabling tap-to-click via PointerTuning suppresses synthetic clicks.
	m.SetPointer(PointerTuning{NoTapToClick: true})
	t4 := t3.Add(time.Second)
	m.handle(input.Event{Kind: input.Touch, Code: 0, Down: true, X: 100, Y: 100, Time: t4})
	m.handle(input.Event{Kind: input.Touch, Code: 1, Down: true, X: 140, Y: 100, Time: t4.Add(10 * time.Millisecond)})
	m.handle(input.Event{Kind: input.Touch, Code: 0, Down: false, X: 100, Y: 100, Time: t4.Add(40 * time.Millisecond)})
	m.handle(input.Event{Kind: input.Touch, Code: 1, Down: false, X: 140, Y: 100, Time: t4.Add(50 * time.Millisecond)})
	if rightClicks != 2 {
		t.Fatalf("disabled tap-to-click produced %d rightClicks, want 2", rightClicks)
	}
}

func TestContextMenuOpenSelectDismiss(t *testing.T) {
	m := deskScene(t, image.Pt(1280, 800), 1)
	items := []MenuItem{
		{Label: "New Terminal"},
		{Label: "Open Gomium"},
		{Label: "Open Files"},
		{Label: "Open Editor"},
		{Rule: true},
		{Label: "Settings…"},
	}
	var clicks []int
	m.opt.OverlayClick = func(i int) {
		clicks = append(clicks, i)
		if i == -1 || i >= 0 {
			m.overlayTitle = ""
			m.overlayMenu = nil
		}
	}
	m.opt.RightClick = func(_ *Window, p image.Point) bool {
		m.overlayTitle = "Desktop"
		m.overlayMenu = &menuList{Menu: Menu{Title: "Desktop", Items: items, Here: true, At: p, Sel: -1}}
		return true
	}

	// 1. Right-click opens context menu at pointer.
	m.ptr = image.Pt(300, 300)
	m.handle(input.Event{Kind: input.Button, Code: 1, Down: true})
	m.handle(input.Event{Kind: input.Button, Code: 1, Down: false})
	if m.overlayMenu == nil || m.overlayTitle != "Desktop" {
		t.Fatalf("right click did not open context menu")
	}

	// 2. Click on item 1 ("Open Gomium") selects it and closes the menu.
	_, _, placed := m.overlayMenu.place(m)
	m.ptr = rectCenter(placed[1].r)
	m.handle(input.Event{Kind: input.Button, Code: 0, Down: true})
	m.handle(input.Event{Kind: input.Button, Code: 0, Down: false})
	if len(clicks) != 1 || clicks[0] != 1 {
		t.Fatalf("click on item 1: clicks=%v, want [1]", clicks)
	}
	if m.overlayMenu != nil {
		t.Fatal("menu still open after selecting item")
	}

	// 3. Re-open and click outside to dismiss (-1).
	m.ptr = image.Pt(300, 300)
	m.handle(input.Event{Kind: input.Button, Code: 1, Down: true})
	if m.overlayMenu == nil {
		t.Fatal("re-open failed")
	}
	m.ptr = image.Pt(50, 750) // outside menu box
	m.handle(input.Event{Kind: input.Button, Code: 0, Down: true})
	if len(clicks) != 2 || clicks[1] != -1 || m.overlayMenu != nil {
		t.Fatalf("outside click did not dismiss: clicks=%v menu=%v", clicks, m.overlayMenu)
	}

	// 4. Re-open and press Escape (0x29) to dismiss.
	m.ptr = image.Pt(300, 300)
	m.handle(input.Event{Kind: input.Button, Code: 1, Down: true})
	if m.overlayMenu == nil {
		t.Fatal("re-open for Escape failed")
	}
	m.handle(input.Event{Kind: input.KeyDown, Code: 0x29})
	if m.overlayMenu != nil || m.overlayTitle != "" {
		t.Fatal("Escape did not dismiss context menu")
	}
}
