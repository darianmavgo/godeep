package gomiumgio

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// The eyedropper of the tools' color picker takes the color of the page under the mouse,
// and Escape leaves the declaration as it was.
func TestToolsEyeDropper(t *testing.T) {
	const doc = `data:text/html,<title>x</title><style>h1{color:rgb(1,2,3)}</style><body style="margin:0"><h1 style="margin:0;height:40px">x</h1><div style="height:900px;background:rgb(200,100,50)"></div>`
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), doc)
	tab := r.win.tab()
	frames := func(n int) {
		for range n {
			r.frame(16*time.Millisecond, r.win.Frame)
			time.Sleep(5 * time.Millisecond)
		}
	}
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	r.toolsRun(`(async () => {
		const C = await import("devtools://devtools/bundled/core/common/common.js"), D = await import("devtools://devtools/bundled/core/sdk/sdk.js");
		const m = D.TargetManager.TargetManager.instance().primaryPageTarget().model(D.DOMModel.DOMModel), d = await m.requestDocument();
		await C.Revealer.reveal(m.nodeForId(await m.querySelector(d.id, "h1")));
	})(); 0`)
	r.toolsSay("rgb(1,2,3)")
	frames(40)
	x, y := r.toolsButton(r.toolsLabel("Open color picker"))
	top := float32(tab.tools.tab.viewY)
	r.click(x, y+top)
	frames(60)
	color := func() string { return r.eval(`getComputedStyle(document.querySelector("h1")).color`) }
	pick := func() {
		t.Helper()
		x, y := r.toolsButton(r.toolsLabel("Eye dropper"))
		r.click(x, y+top)
		for end := time.Now().Add(10 * time.Second); !r.win.dropper.shows(); {
			if time.Now().After(end) {
				t.Fatal("no eyedropper after a click on its button")
			}
			frames(1)
		}
		frames(2)
	}
	px, py := float32(tab.viewX+60), float32(tab.viewY+200)
	pick()
	r.pointer(pointer.Move, px, py, 0)
	frames(5)
	if c := r.router.Cursor(); c != pointer.CursorNone {
		t.Errorf("the system's cursor is %v beside the magnifier", c)
	}
	r.press(key.NameEscape, 0)
	frames(20)
	if r.win.dropper.shows() {
		t.Fatal("Escape doesn't end it")
	}
	if got := color(); got != "rgb(1, 2, 3)" {
		t.Errorf("after Escape the color is %s", got)
	}
	pick()
	r.pointer(pointer.Move, px, py, 0)
	time.Sleep(dropperWait)
	r.click(px, py)
	frames(40)
	if r.win.dropper.shows() {
		t.Error("a click doesn't end it")
	}
	if got := color(); got != "rgb(200, 100, 50)" {
		t.Errorf("the color taken is %s", got)
	}
}

// toolsLabel is the first label or title in the tools that begins with start.
func (r *settingsRig) toolsLabel(start string) string {
	r.t.Helper()
	return r.toolsRun(`(() => { const find = (n) => {
		if (n.nodeType === 1) for (const l of [n.getAttribute("aria-label"), n.title]) if (l?.startsWith?.(` + strconv.Quote(start) + `)) return l;
		for (const c of [...(n.shadowRoot ? n.shadowRoot.childNodes : []), ...n.childNodes]) { const f = find(c); if (f) return f; } };
		return find(document.documentElement) || "nothing: " + ` + strconv.Quote(start) + `; })()`)
}

// toolsRun runs a script in the tools' page.
func (r *settingsRig) toolsRun(js string) string {
	r.t.Helper()
	got, _, err := r.win.tab().tools.tab.WebPage().Runtime.EvalText(js, "test")
	if err != nil {
		r.t.Fatal(err)
	}
	if s, err := strconv.Unquote(got); err == nil {
		got = s
	}
	return strings.TrimSpace(got)
}
