package gomiumgio

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/key"
)

// A part of the page that is edited takes the keys, and has a caret, as a field
// does; so does one in a frame, as older editors have.
func TestEditableAreaTakesKeys(t *testing.T) {
	for name, c := range map[string][2]string{
		"page":  {`<!doctype html><body style="margin:0"><div contenteditable id=e style="font:16px Arial;padding:20px">ab</div><script></script>`, `e.innerHTML`},
		"frame": {`<!doctype html><body style="margin:0"><iframe id=f style="border:0" srcdoc="<body style='margin:0;padding:20px;font:16px Arial' contenteditable oninput='parent.postMessage(this.innerHTML, String.fromCharCode(42))'>ab</body>"></iframe><script>onmessage = (e) => { window.got = e.data }</script>`, `got`},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(image.Pt(800, 600))
			w := open(t, writeHTML(t, "edit.html", c[0]))
			frames := func() {
				for range 20 {
					r.frame(16*time.Millisecond, w.webView)
					w.takeBack(-1)
				}
			}
			until := func(js, want string) (got any, err error) {
				for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
					frames()
					if got, err = w.web.page.EvalV8(t.Context(), js); err == nil && got == want {
						break
					}
				}
				return got, err
			}
			until("document.readyState", "complete") // with what is in the frame
			frames()
			r.router.Source().Execute(key.FocusCmd{Tag: &w.web.viewTag})
			r.click(30, 28)
			frames()
			r.router.Queue(key.Event{Name: key.NameEnd, State: key.Press})
			frames()
			x := w.web.ring.caret[0]
			r.router.Queue(key.Event{Name: "B", Modifiers: key.ModShortcut, State: key.Press})
			frames()
			r.router.Queue(key.EditEvent{Text: "mm"})
			frames()
			if got, err := until(c[1], "ab<b>mm</b>"); err != nil || got != "ab<b>mm</b>" {
				t.Fatalf("%q, %v", got, err)
			}
			if at := w.web.ring.caret; !w.web.ring.shown || x < 30 || at[0] < x+20 || at[1] < 18 || at[3] < 14 {
				t.Errorf("the caret went from %v to %v", x, at)
			}
		})
	}
}
