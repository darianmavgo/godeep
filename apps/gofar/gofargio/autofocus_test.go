package gofargio

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/key"
)

// What is typed as a page opens goes to the field that asks for the focus,
// without a click.
func TestAutofocusTakesTheKeys(t *testing.T) {
	r := newRig(image.Pt(800, 600))
	w := open(t, writeHTML(t, "auto.html", `<!doctype html><input id=a><input id=b autofocus>`))
	r.router.Source().Execute(key.FocusCmd{Tag: &w.web.viewTag}) // as after an address or a click on a link
	for range 3 {
		r.frame(16*time.Millisecond, w.webView)
	}
	r.router.Queue(key.EditEvent{Text: "m"})
	r.frame(16*time.Millisecond, w.webView)
	w.takeBack(-1)
	if got := w.web.page.Doc.ByID("b").Get("value"); got != "m" {
		t.Errorf("the field has %q, want m", got)
	}
}
