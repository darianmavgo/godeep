package layout

import (
	"math"
	"strings"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

func layoutDoc(t *testing.T, html string, viewport float64) (*dom.Node, *Box) {
	t.Helper()
	doc, err := dom.Parse(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	ua, _ := css.ParseUserAgent()
	return doc, Layout(doc, css.Apply(doc, ua), nil, nil, viewport)
}

// An inline-block button whose content holds block-level children (Google's
// Material buttons: ripple divs plus a span label) keeps its own atomic box
// instead of being flattened into its text.
func TestAtomicInlineButtonWithBlockChildrenKeepsBox(t *testing.T) {
	doc, root := layoutDoc(t, `<!doctype html><html><body style="margin:0">
		<div id="wrap"><button id="next" style="display:inline-block;width:77px;height:40px;padding:0;border:0">
			<div style="position:absolute"></div><div></div><span id="label">Next</span>
		</button></div></body></html>`, 800)
	btn := doc.ByID("next")
	b := FindBox(root, btn)
	if b == nil {
		t.Fatal("no box for button")
	}
	if math.Abs(b.W-77) > 0.5 || math.Abs(b.H-40) > 0.5 {
		t.Errorf("button box %.1fx%.1f, want 77x40", b.W, b.H)
	}
	x, y, w, h, ok := NodeRect(root, btn)
	if !ok || w < 76 || h < 39 {
		t.Errorf("NodeRect(button) = %v %v %v %v %v", x, y, w, h, ok)
	}
	if lx, ly, lw, lh, ok := NodeRect(root, doc.ByID("label")); !ok || lw <= 0 || lh <= 0 ||
		lx < x-0.5 || ly < y-0.5 || lx+lw > x+w+0.5 || ly+lh > y+h+0.5 {
		t.Errorf("label rect %v %v %v %v %v outside button %v %v %v %v", lx, ly, lw, lh, ok, x, y, w, h)
	}
}

func TestIsAtomicInlineDisplay(t *testing.T) {
	for _, d := range []string{"inline-block", "inline-flex", "inline-grid", "inline-table"} {
		if !isAtomicInlineDisplay(d) {
			t.Errorf("%s not atomic", d)
		}
	}
	for _, d := range []string{"inline", "block", "flex", ""} {
		if isAtomicInlineDisplay(d) {
			t.Errorf("%s atomic", d)
		}
	}
}

func TestNodeRectInlineUnion(t *testing.T) {
	doc, root := layoutDoc(t, `<!doctype html><html><body style="margin:0">
		<p style="width:120px;margin:0">aaa <a id="l" href="#">one two three four five six</a> end</p></body></html>`, 800)
	x, y, w, h, ok := NodeRect(root, doc.ByID("l"))
	if !ok || w <= 0 || h <= 0 {
		t.Fatalf("NodeRect(inline) = %v %v %v %v %v", x, y, w, h, ok)
	}
	// The link wraps over several lines, so its union is taller than a line.
	if h < 25 {
		t.Errorf("wrapped link height %.1f, want several lines", h)
	}
	if _, _, _, _, ok := NodeRect(root, dom.NewElement(doc, "div")); ok {
		t.Error("detached node has a rect")
	}
}
