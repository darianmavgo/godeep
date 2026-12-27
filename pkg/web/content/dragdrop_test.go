package content

import "testing"

// Escape gives up what the mouse drags: what it is over hears that it has gone, its source that
// nothing came of it, and the mouse works as before. What the events are otherwise is
// compared with Chromium in devtools' TestDrag.
func TestDragGivenUp(t *testing.T) {
	p := pressPage(t, `<div id=a draggable=true style="height:50px">a</div><div id=b style="height:50px">b</div><script>var log = [];
		for (const n of ["dragstart", "dragleave", "drop", "dragend", "click", "mousemove"]) addEventListener(n, (e) => log.push(n + " " + e.target.id + (e.dataTransfer && n === "dragend" ? " " + e.dataTransfer.dropEffect : "")));
		b.ondragover = (e) => e.preventDefault();</script>`)
	said := func(want string) {
		t.Helper()
		if s, err := p.Runtime.EvalValue(`log.splice(0).join()`, "test"); err != nil || s != `"`+want+`"` {
			t.Errorf("%s %v, want %q", s, err, want)
		}
	}
	for _, giveUp := range []func(){
		func() { p.KeyInput(nil, KeyInputEvent{Key: "Escape", Down: true}); p.Release(10, 60, nil) },
		p.CancelPress,
	} {
		p.sel.clicks = 0 // a double click drags nothing
		p.Press(10, 10, nil)
		p.MouseMove(10, 60)
		p.MouseMove(10, 61)
		if !p.Dragging() || p.dragOver.op != DragCopy {
			t.Fatalf("nothing is dragged: %+v", p.dragOver)
		}
		said("mousemove a,mousemove b,dragstart a")
		giveUp()
		said("dragleave b,dragend a none")
		if p.Dragging() || p.press.held {
			t.Error("the drag goes on")
		}
		p.MouseMove(10, 70)
		said("mousemove b")
	}
	p.sel.clicks = 0
	p.Click(10, 10, nil)
	said("mousemove a,click a")
}

// What can be dragged says so: links and pictures by themselves, the rest if it is asked to.
func TestDraggable(t *testing.T) {
	p := pressPage(t, `<a id=a href=x></a><a id=b></a><img id=c><img id=d draggable=FALSE><p id=e></p><p id=f draggable=True></p><p id=g draggable=x></p><script></script>`)
	if s, err := p.Runtime.EvalValue(`[a, b, c, d, e, f, g].map((e) => +e.draggable).join("")`, "test"); err != nil || s != `"1010010"` {
		t.Errorf("%s %v", s, err)
	}
}
