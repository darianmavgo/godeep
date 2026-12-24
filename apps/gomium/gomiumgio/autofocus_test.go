package gomiumgio

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
)

// What is typed as a page opens goes to the field that asks for the focus,
// without a click. Nothing gives the page the keyboard first: a window begins
// with it nowhere.
func TestAutofocusTakesTheKeys(t *testing.T) {
	const field = `<!doctype html><input id=a><input id=b autofocus>`
	const later = `<!doctype html><input id=a><input id=b><script>setTimeout(() => b.focus(), 50)</script>`
	for _, c := range []struct {
		name, page string
		bar        int // the frame at which the address gets the keyboard
		want       string
	}{
		{"nowhere", field, -1, "m"},
		{"address", field, 0, ""}, // someone is about to type there
		{"script", later, -1, "m"},
		{"typing an address", later, 1, ""}, // focus() doesn't take it away
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(image.Pt(800, 600))
			w := open(t, writeHTML(t, "auto.html", c.page))
			frame := func(i int) {
				r.frame(16*time.Millisecond, func(gtx layout.Context) {
					event.Op(gtx.Ops, &w.bar)
					for {
						if _, ok := gtx.Event(key.FocusFilter{Target: &w.bar}); !ok {
							break
						}
					}
					if i == c.bar {
						gtx.Execute(key.FocusCmd{Tag: &w.bar})
					}
					if i > 0 || c.bar != 0 {
						w.webView(gtx)
					}
				})
			}
			for i := range 20 {
				frame(i)
				time.Sleep(10 * time.Millisecond)
			}
			r.router.Queue(key.EditEvent{Text: "m"})
			frame(20)
			w.takeBack(-1)
			if got := w.web.page.Doc.ByID("b").Get("value"); got != c.want {
				t.Errorf("the field has %q, want %q", got, c.want)
			}
		})
	}
}
