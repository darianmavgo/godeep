package gomiumgio

import (
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
)

func TestSuperLFocusesOmnibarFromFocusedPage(t *testing.T) {
	pageHTML := `<!doctype html><html><body>
		<input id="q" value="hello" style="width:200px;height:30px">
		<script>
			window.addEventListener('keydown', function(e) {
				if (e.key === 'l' || e.key === 'L') e.preventDefault();
			});
		</script>
	</body></html>`
	u := writeHTML(t, "superl.html", pageHTML)
	tab := open(t, u)
	r := newRig(image.Pt(1000, 700))
	runFrames := func(n int) {
		for range n {
			r.frame(20*time.Millisecond, func(gtx layout.Context) {
				tab.win.Frame(gtx)
			})
			tab.takeBack(-1)
		}
	}
	runFrames(4)

	// Click into the web page so the web view has focus.
	r.click(100, 160)
	runFrames(3)
	if tab.omni.focused {
		t.Fatal("expected omnibar unfocused after clicking page")
	}

	// Super/Command/Shortcut+L must focus the omnibar and select the full URL
	// even when the page is focused and calls preventDefault() on keydown.
	for _, mods := range []key.Modifiers{key.ModCommand, key.ModSuper, key.ModShortcut} {
		r.click(100, 160)
		runFrames(3)
		r.router.Queue(key.Event{Name: "L", Modifiers: mods, State: key.Press})
		runFrames(3)
		if !tab.omni.focused {
			t.Fatalf("mods=%v: expected omnibar focused after L shortcut", mods)
		}
		if sel := tab.bar.SelectedText(); !strings.Contains(sel, "superl.html") {
			t.Fatalf("mods=%v: expected full URL selected in omnibar, got %q (text=%q)", mods, sel, tab.bar.Text())
		}
	}
}
