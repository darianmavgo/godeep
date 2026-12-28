package devtools

import (
	"fmt"
	"strings"
	"testing"
)

// A client that has the person choose an element hears of the mouse that another one moves,
// and the page doesn't.
func TestPickWithAnothersMouse(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<!DOCTYPE html><body style="margin:0"><div id=d style="width:100px;height:100px" onclick="window.clicked = 1">x</div>`}))
	picks, moves := newTalker(t, b), newTalker(t, b)
	for _, d := range []string{"DOM", "Overlay"} {
		picks.must(d+".enable", "{}")
	}
	picks.must("Overlay.setInspectMode", `{"mode": "searchForNode", "highlightConfig": {}}`)
	count := func(event string) (n int) {
		for _, e := range picks.said() {
			n += strings.Count(e, `"`+event+`"`)
		}
		return n
	}
	for _, typ := range []string{"mouseMoved", "mousePressed", "mouseReleased"} {
		moves.must("Input.dispatchMouseEvent", fmt.Sprintf(`{"type": %q, "x": 50, "y": 50, "button": "left", "clickCount": 1}`, typ))
	}
	if n, clicked := count("Overlay.inspectNodeRequested"), moves.eval(`String(window.clicked)`); n != 1 || clicked != "undefined" {
		t.Errorf("chosen %d times, clicked: %s", n, clicked)
	}
	for i, c := range []*talker{moves, picks} {
		c.must("Input.dispatchKeyEvent", `{"type": "keyDown", "key": "Escape", "code": "Escape", "windowsVirtualKeyCode": 27}`)
		if n := count("Overlay.inspectModeCanceled"); n != i+1 {
			t.Errorf("canceled %d times, not %d", n, i+1)
		}
	}
}
