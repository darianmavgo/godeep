package gomiumgio

import (
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// The console in the drawer shows its whole list after the tools went from the bottom,
// where the drawer is beside the panel, to a narrow window, where it is below.
func TestToolsDrawerMoves(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), `data:text/html,<title>x</title><body>page<script>for (let i = 0; i < 9; i++) console.log("line " + i)</script>`)
	tab := r.win.tab()
	var opened []*ToolsWindow
	r.win.opt.OpenTools = func(w *ToolsWindow) { opened = append(opened, w) }
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	var out *rig
	settled := func() {
		for range 80 {
			r.frame(16*time.Millisecond, r.win.Frame)
			if out != nil {
				out.frame(16*time.Millisecond, opened[0].Frame)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	click := func(name string) {
		t.Helper()
		x, y := r.toolsButton(name)
		r.click(x, y+float32(tab.tools.tab.viewY))
		settled()
	}
	click("Customize and control DevTools")
	click("Dock to bottom")
	r.press(key.NameEscape, 0)
	settled()
	r.toolsSay("line 8")
	shot(t, r.win, "drawer-beside", image.Pt(1264, 892))
	click("Customize and control DevTools")
	click("Undock into separate window")
	if len(opened) == 0 {
		t.Fatal("the tools have no window")
	}
	out = newRig(image.Pt(640, 640))
	settled()
	shot(t, opened[0], "drawer-below", image.Pt(640, 640))
	got, _, err := tab.tools.tab.WebPage().Runtime.EvalText(`(() => { const list = document.querySelector("#console-messages"); return list.clientHeight + " of " + list.parentElement.clientHeight; })()`, "test")
	if high, of, _ := strings.Cut(got, " of "); err != nil || high != of || high == "0" {
		t.Errorf("the console's list is %s pixels high (%v)", got, err)
	}
}

// "Focus page" in the command menu gives the keyboard back to the page.
func TestToolsFocusPage(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), "data:text/html,<title>A</title><body>x")
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	r.frame(50*time.Millisecond, r.win.Frame)
	r.frame(50*time.Millisecond, r.win.Frame)
	if r.router.Source().Focused(&r.win.tab().web.viewTag) {
		t.Fatal("the page has the keyboard beside new tools")
	}
	js := `import("./ui/legacy/legacy.js").then((u) => u.ActionRegistry.ActionRegistry.instance().getAction("inspector-main.focus-debuggee").execute()); 0`
	if _, _, err := r.win.tab().tools.tab.WebPage().Runtime.EvalText(js, "test"); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); !r.router.Source().Focused(&r.win.tab().web.viewTag); {
		if time.Now().After(end) {
			t.Fatal("the page doesn't have the keyboard")
		}
		r.frame(16*time.Millisecond, r.win.Frame)
	}
}
