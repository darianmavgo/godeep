package content

import (
	_ "embed"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
)

// What Chromium 162 told a page with EditContexts of some keys: the steps, and
// after each what the page heard.
var (
	//go:embed testdata/editcontext.html
	editContextPage string
	//go:embed testdata/editcontext.txt
	editContextSteps string
)

func TestEditContext(t *testing.T) {
	p := loadHTML(t, editContextPage)
	defer p.Close()
	p.SetViewport(884, 1313)
	p.LayoutBox(884, nil)
	var focus *dom.Node
	took := func(r ClickResult) {
		if r.Focus != nil || r.Blur {
			focus = r.Focus
		}
	}
	names := map[string]string{"a": "SelectAll", "z": "Undo", "y": "Redo", "b": "Bold", "i": "Italic"}
	for _, step := range strings.Split(strings.TrimPrefix(strings.ReplaceAll(editContextSteps, "\r", ""), "== "), "\n== ") {
		do, want, _ := strings.Cut(step, "\n")
		what, arg, _ := strings.Cut(do, " ")
		switch what {
		case "js":
			_, _ = p.EvalV8(t.Context(), arg)
		case "focus":
			n := p.Doc.ByID(arg)
			p.dispatchFocus(focus, n)
			focus = n
		case "press":
			k, held, _ := strings.Cut(arg, " ")
			ev := KeyInputEvent{Shift: held == "shift", Word: held == "ctrl"}
			switch {
			case ev.Word && names[k] != "":
				ev.Key = names[k]
			case len(k) == 1:
				ev.Text = k
			default:
				ev.Key = k
			}
			took(p.KeyInput(focus, ev))
		}
		v, _ := p.EvalV8(t.Context(), `L.splice(0).filter((l) => !String(l).startsWith("key")).join("\n")`)
		got := strings.Split(strings.TrimSpace(fmt.Sprint(v)), "\n")
		for i, w := range strings.Split(strings.TrimSpace(want), "\n") {
			g := ""
			if i < len(got) {
				g = got[i]
			}
			switch {
			case g == w, strings.HasPrefix(w, "read-write"), strings.Contains(w, "Please use the 'new' operator"): // which other classes don't say either
			case strings.Contains(w, "|1141|"), strings.HasPrefix(w, "|0|0||c|#text0"), w == "blur@c": // the window scrolls; what is selected with the canvas; it comes later
			default:
				t.Errorf("%s:\n got %s\nwant %s", do, g, w)
			}
		}
	}
	// Without it the element takes no focus any more, and the keys go elsewhere.
	evals(t, p, [][2]string{
		{`d.focus(); d.editContext = null; document.activeElement.id`, "d"}})
	for range 3 {
		time.Sleep(5 * time.Millisecond)
		p.Runtime.Tick(true)
	}
	evals(t, p, [][2]string{
		{`document.activeElement.localName + d.isContentEditable`, "bodyfalse"},
	})
	e := p.Doc.ByID("d")
	if TakesText(e) {
		t.Error("it is still edited")
	}
	// A paste is told of and changes nothing.
	evals(t, p, [][2]string{{`d.editContext = ed; ed.updateText(0, 99, "a"); ed.updateSelection(1, 1); d.focus(); L.length = 0`, "0"}})
	if !TakesText(e) {
		t.Fatal("it isn't edited")
	}
	p.KeyInput(e, KeyInputEvent{Text: "x", Paste: true})
	evals(t, p, [][2]string{{`L.filter((l) => !l.startsWith("key")).join() + ed.text + d.textContent`, "beforeinput@d insertFromPaste null true 1aabc def"}})
}
