package gomiumgio

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
)

func TestOmniboxHoverAndClickSelect(t *testing.T) {
	page := writeHTML(t, "one.html", `<!doctype html><title>One</title><p>one</p>`)
	tab := open(t, page)
	w := tab.win
	r := newRig(image.Pt(1000, 700))
	run := func() { r.frame(16*time.Millisecond, w.Frame) }
	run()
	run()

	box := tab.omni.rect.Add(image.Pt(0, int(stripH)))
	if box.Empty() {
		t.Fatal("omnibox was not laid out")
	}
	textX := float32(box.Min.X + 80)
	textY := float32(box.Min.Y + box.Dy()/2)

	r.pointer(pointer.Move, textX, textY, 0)
	run()
	if !tab.omni.hovered {
		t.Fatal("pointer over the omnibox did not hover it")
	}
	if got := r.router.Cursor(); got != pointer.CursorText {
		t.Fatalf("cursor over omnibox = %v, want CursorText", got)
	}
	if tab.omniboxFill(false) == tab.pal.field {
		t.Fatal("hovered omnibox kept its resting fill")
	}

	// The click that focuses the omnibox selects the whole address.
	r.click(textX, textY)
	run()
	run()
	if !r.router.Source().Focused(&tab.bar) {
		t.Fatal("click did not focus the omnibox")
	}
	start, end := tab.bar.Selection()
	if min(start, end) != 0 || max(start, end) != tab.bar.Len() || tab.bar.Len() == 0 {
		t.Fatalf("focusing click selected %d..%d of %d, want all", start, end, tab.bar.Len())
	}

	// A later click places the caret.
	later := 2 * time.Second
	r.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(textX, textY), Time: later})
	r.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Position: f32.Pt(textX, textY), Buttons: pointer.ButtonPrimary, Time: later})
	r.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(textX, textY), Time: later + 20*time.Millisecond})
	run()
	start, end = tab.bar.Selection()
	if start != end {
		t.Fatalf("second click left selection %d..%d, want a caret", start, end)
	}

	// Dragging out of an unfocused omnibox keeps the dragged range.
	r.click(20, 400)
	run()
	run()
	drag := 4 * time.Second
	r.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(textX, textY), Time: drag})
	r.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Position: f32.Pt(textX, textY), Buttons: pointer.ButtonPrimary, Time: drag})
	run()
	r.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(textX+60, textY), Buttons: pointer.ButtonPrimary, Time: drag + 20*time.Millisecond})
	run()
	r.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(textX+60, textY), Time: drag + 40*time.Millisecond})
	run()
	start, end = tab.bar.Selection()
	if min(start, end) == 0 && max(start, end) == tab.bar.Len() {
		t.Fatalf("drag selected the whole address %d..%d", start, end)
	}

	r.pointer(pointer.Move, 20, 400, 0)
	run()
	if tab.omni.hovered {
		t.Fatal("omnibox stayed hovered after the pointer left")
	}

	// A click on what is before the address is not one on the address.
	r.click(20, 400)
	run()
	run()
	r.click(float32(box.Min.X+17), textY)
	run()
	run()
	if !tab.info.open || r.router.Source().Focused(&tab.bar) {
		t.Fatalf("a click on the icon: the list is open %v, the address has the focus %v", tab.info.open, r.router.Source().Focused(&tab.bar))
	}

	if tab.omni.right <= 0 || tab.omni.right >= box.Dx()-8 {
		t.Fatalf("bookmark star was not laid out (right=%d width=%d)", tab.omni.right, box.Dx())
	}
	{
		starX := float32(box.Max.X - 16)
		r.pointer(pointer.Move, starX, textY, 0)
		run()
		if got := r.router.Cursor(); got == pointer.CursorText {
			t.Fatal("star button showed the text cursor")
		}
	}
}
