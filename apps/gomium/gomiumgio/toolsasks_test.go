package gomiumgio

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// What the developer tools ask by confirm() is shown over their tab, or in the window that
// they have, and they go on with the answer.
func TestToolsAsk(t *testing.T) {
	waitLikeTheWindow(t) // a question holds a script
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), "data:text/html,<title>One</title><h1>One</h1>")
	var opened []*ToolsWindow
	r.win.opt.OpenTools = func(w *ToolsWindow) { opened = append(opened, w) }
	r.win.tab().openTools("elements", nil)
	r.toolsSay("Styles", "Computed")
	tools := r.win.tab().tools
	out := newRig(image.Pt(640, 640))
	frame := func() {
		r.frame(16*time.Millisecond, r.win.Frame) // run waits for scripts, and one stands still
		if len(opened) > 0 {
			out.frame(16*time.Millisecond, opened[0].Frame)
		}
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
			if frame(); time.Now().After(end) {
				t.Fatal("not in time:", what)
			}
		}
	}
	for _, own := range []bool{false, true} {
		in := r.rig
		if own {
			tools.tell(func(layout.Context) { tools.dock(false) })
			until("the window", func() bool { return len(opened) == 1 })
			in = out
		}
		for answer, want := range map[key.Name]string{key.NameReturn: "true", key.NameEscape: "false"} {
			r.toolsRun(`globalThis.said = ""; setTimeout(() => { globalThis.said = String(confirm("Really?")) }, 100); ""`) // not in this call, which would wait
			until("the question", func() bool { d := tools.tab.dialog(); return d != nil && !d.since.IsZero() })
			in.now = in.now.Add(questionReady)
			in.router.Queue(key.Event{Name: answer, State: key.Press}, key.Event{Name: answer, State: key.Release})
			until("the answer", func() bool { return tools.tab.dialog() == nil })
			got := ""
			until("what the tools do then", func() bool { got = r.toolsRun(`said`); return got != "" })
			if got != want {
				t.Errorf("in a window of their own %v: %s says %s", own, answer, got)
			}
		}
	}
	opened[0].Closed()
	r.win.Closed()
}
