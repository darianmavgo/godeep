package layout

import (
	"math"
	"strings"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

func layoutHTML(t *testing.T, html string, viewport float64) *Box {
	t.Helper()
	doc, err := dom.Parse(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	ua, _ := css.ParseUserAgent()
	styles := css.Apply(doc, ua)
	return Layout(doc, styles, nil, nil, viewport)
}

func TestFloatRightWrapsTextAndClearDropsBelow(t *testing.T) {
	root := layoutHTML(t, `<!doctype html><html><body style="margin:0">
		<div id="wrap" style="width:600px">
			<div id="box" style="float:right; width:200px; height:100px">Side</div>
			<p id="p1" style="margin:0">Word1 word2 word3 word4 word5 word6 word7 word8 word9 word10 word11 word12.</p>
			<div id="cleared" style="clear:right; height:20px">After</div>
		</div>
	</body></html>`, 800)

	box := root.ByID("box")
	p1 := root.ByID("p1")
	cleared := root.ByID("cleared")
	if box == nil || p1 == nil || cleared == nil {
		t.Fatalf("missing boxes: box=%v p1=%v cleared=%v", box, p1, cleared)
	}
	// Floated box must be aligned to right edge of 600px container.
	if math.Abs(box.X-400) > 1 {
		t.Errorf("float right X = %.1f, want 400", box.X)
	}
	// Paragraph starts beside the float (at Y=0), not pushed below it.
	if p1.Y >= box.H {
		t.Errorf("paragraph Y = %.1f should start beside float (H=%.1f)", p1.Y, box.H)
	}
	// All lines in p1 overlapping the float must stay left of box.X (400).
	for _, ln := range p1.Lines {
		if ln.Y < box.Y+box.H {
			for _, r := range ln.Runs {
				if r.X+r.W > box.X+1 {
					t.Errorf("line run %q ends at %.1f, overlaps right float at %.1f", r.Text, r.X+r.W, box.X)
				}
			}
		}
	}
	// Cleared block must start at or below the float's bottom.
	if cleared.Y < box.Y+box.H-0.5 {
		t.Errorf("cleared Y = %.1f, want >= %.1f", cleared.Y, box.Y+box.H)
	}
}

func TestAtomicInlineBlockAndInlineFlexSideBySide(t *testing.T) {
	root := layoutHTML(t, `<!doctype html><html><body style="margin:0">
		<div id="row" style="width:600px">
			<span id="a" style="display:inline-block; width:100px; height:30px">One</span>
			<span id="b" style="display:inline-flex; width:120px; height:30px"><span>Two</span></span>
			<button id="c" style="width:80px; height:30px">Go</button>
		</div>
	</body></html>`, 800)

	a := root.ByID("a")
	b := root.ByID("b")
	c := root.ByID("c")
	if a == nil || b == nil || c == nil {
		t.Fatalf("missing inline boxes: a=%v b=%v c=%v", a, b, c)
	}
	// All three stand on one line by their text: the button's is in its middle,
	// so the others, whose text is at the top, stand lower.
	if math.Abs(a.Y-b.Y) > 1 || c.Y >= a.Y || c.Y+c.H <= a.Y {
		t.Errorf("inline boxes not on same line: tops a=%.1f b=%.1f c=%.1f", a.Y, b.Y, c.Y)
	}
	if !(a.X < b.X && b.X < c.X) {
		t.Errorf("inline boxes not ordered left-to-right: a.X=%.1f b.X=%.1f c.X=%.1f", a.X, b.X, c.X)
	}
	// HitTest must resolve inside atomic inline boxes.
	if hit := root.HitTest(b.X+10, b.Y+10, View{}); hit == nil {
		t.Errorf("HitTest missed inline-flex box b")
	}
}

func TestFlexAutoMarginsAndAlignSelf(t *testing.T) {
	root := layoutHTML(t, `<!doctype html><html><body style="margin:0">
		<div id="nav" style="display:flex; width:600px; height:60px; align-items:flex-start">
			<div id="left" style="width:100px; height:20px">L</div>
			<div id="right" style="width:100px; height:20px; margin-left:auto; align-self:flex-end">R</div>
		</div>
	</body></html>`, 800)

	left := root.ByID("left")
	right := root.ByID("right")
	if left == nil || right == nil {
		t.Fatalf("missing flex items: left=%v right=%v", left, right)
	}
	if math.Abs(left.X-0) > 1 {
		t.Errorf("left.X = %.1f, want 0", left.X)
	}
	if math.Abs(right.X-500) > 1 {
		t.Errorf("right.X = %.1f, want 500 (pushed right by margin-left:auto)", right.X)
	}
	if math.Abs(right.Y-40) > 1 {
		t.Errorf("right.Y = %.1f, want 40 (pushed bottom by align-self:flex-end)", right.Y)
	}
}

func TestGridAreasMultiRowSpanAndIntrinsicColumn(t *testing.T) {
	root := layoutHTML(t, `<!doctype html><html><body style="margin:0">
		<div id="page" style="display:grid; width:800px; grid-template-columns: 150px minmax(0, 1fr) min-content; grid-template-rows: min-content 1fr; grid-template-areas: 'side head aside' 'side body aside'">
			<div id="side" style="grid-area:side; height:400px">Sidebar</div>
			<div id="head" style="grid-area:head; height:40px">Title</div>
			<div id="body" style="grid-area:body; height:100px">Body</div>
			<div id="aside" style="grid-area:aside; width:150px; height:200px">Aside</div>
		</div>
	</body></html>`, 800)

	head := root.ByID("head")
	body := root.ByID("body")
	aside := root.ByID("aside")
	if head == nil || body == nil || aside == nil {
		t.Fatalf("missing grid items: head=%v body=%v aside=%v", head, body, aside)
	}
	// Body must sit right below head (Y=40), NOT pushed down to Y=400 by the multi-row sidebar!
	if math.Abs(body.Y-40) > 1 {
		t.Errorf("body.Y = %.1f, want 40 (multi-row sidebar must not inflate row 0)", body.Y)
	}
	// Aside in min-content column must fit inside 800px container (X=650, W=150).
	if math.Abs(aside.X-650) > 1 || math.Abs(head.W-500) > 1 {
		t.Errorf("columns wrong: head.W=%.1f (want 500), aside.X=%.1f (want 650)", head.W, aside.X)
	}
}
