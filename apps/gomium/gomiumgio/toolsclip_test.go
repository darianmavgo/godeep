package gomiumgio

import (
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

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

// In a window of their own the tools have the keys for tabs, and Ctrl+W closes them only.
func TestToolsWindowKeys(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), "data:text/html,<title>A</title><body>x")
	tab := r.win.tab()
	var opened []*ToolsWindow
	r.win.opt.OpenTools = func(w *ToolsWindow) { opened = append(opened, w) }
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	r.press("T", key.ModCtrl)
	r.win.selectTab(0)
	press := func(on *rig, name key.Name, mods key.Modifiers) {
		on.router.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press}, key.Event{Name: name, Modifiers: mods, State: key.Release})
	}
	r.press("D", key.ModCtrl|key.ModShift) // to the bottom
	var out *rig
	settled := func() {
		for range 60 {
			r.frame(16*time.Millisecond, r.win.Frame)
			if out != nil {
				out.frame(16*time.Millisecond, opened[0].Frame)
			}
			time.Sleep(3 * time.Millisecond)
		}
	}
	settled()
	x, y := r.toolsButton("Customize and control DevTools")
	r.click(x, y+float32(tab.tools.tab.viewY))
	settled()
	x, y = r.toolsButton("Undock into separate window")
	r.click(x, y+float32(tab.tools.tab.viewY))
	settled()
	if len(opened) == 0 {
		t.Fatal("the tools have no window")
	}
	out = newRig(image.Pt(640, 640))
	settled()
	page := tab.tools.tab.WebPage()
	if _, _, err := page.Runtime.EvalText(`globalThis.__keys = []; addEventListener("keydown", (e) => __keys.push(e.key), true)`, "test"); err != nil {
		t.Fatal(err)
	}
	out.router.Source().Execute(key.FocusCmd{Tag: &tab.tools.tab.web.viewTag})
	settled()
	press(out, key.NamePageDown, key.ModCtrl)
	settled()
	if got, _, _ := page.Runtime.EvalText(`__keys.join()`, "test"); got != "PageDown" || r.win.cur != 0 {
		t.Errorf("the tools hear of %q, and tab %d is shown", got, r.win.cur)
	}
	press(out, "W", key.ModCtrl)
	settled()
	if !opened[0].Gone() || tab.tools != nil || len(r.win.tabs) != 2 {
		t.Errorf("Ctrl+W: gone %v, %d tabs", opened[0].Gone(), len(r.win.tabs))
	}
}

// "Capture area screenshot": the mouse draws the area over the page, which hears nothing.
func TestToolsCaptureArea(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), `data:text/html,<title>A</title><body>some words<script>var got = 0; onmousedown = () => got++</script>`)
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	page := r.win.tab().tools.tab.WebPage()
	ev := func(js string) string {
		got, _, err := page.Runtime.EvalText(js, "test")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	until := func(js string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); ev(js+` ? "yes" : "no"`) != "yes"; time.Sleep(3 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("never: ", js, " ", ev("String(globalThis.ready)"))
			}
			r.frame(16*time.Millisecond, r.win.Frame)
		}
	}
	ev(`Promise.all([import("./ui/legacy/legacy.js"), import("./core/platform/platform.js")]).then(async ([u, p]) => {
		p.HostRuntime.HOST_RUNTIME.saveScreenshot = async (a) => { const i = new Image(); i.onload = () => { globalThis.size = i.width + "x" + i.height; }; i.src = "data:image/png;base64," + a.base64Png; };
		await u.ActionRegistry.ActionRegistry.instance().getAction("elements.capture-area-screenshot").execute(); globalThis.ready = 1; }).catch((e) => { globalThis.ready = String(e.stack || e); }); 0`)
	until(`globalThis.ready === 1`)
	for range 30 {
		r.frame(16*time.Millisecond, r.win.Frame)
		time.Sleep(3 * time.Millisecond)
	}
	top := float32(r.win.tab().viewY)
	r.pointer(pointer.Move, 40, top+50, 0)
	r.frame(16*time.Millisecond, r.win.Frame)
	r.pointer(pointer.Press, 40, top+50, pointer.ButtonPrimary)
	r.frame(16*time.Millisecond, r.win.Frame)
	r.pointer(pointer.Move, 100, top+90, pointer.ButtonPrimary)
	r.frame(16*time.Millisecond, r.win.Frame)
	r.pointer(pointer.Move, 160, top+130, pointer.ButtonPrimary)
	r.frame(16*time.Millisecond, r.win.Frame)
	r.pointer(pointer.Release, 160, top+130, 0)
	r.frame(16*time.Millisecond, r.win.Frame)
	until(`globalThis.size !== undefined`)
	if got := ev("size"); got != "120x80" {
		t.Errorf("the picture is %s", got)
	}
	if got := r.eval("got + ' ' + getSelection()"); got != "0 " {
		t.Errorf("the page has %q", got)
	}
}
