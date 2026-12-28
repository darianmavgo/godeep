package content_test

import (
	"math"
	"slices"
	"testing"
)

// TestRange checks DOM §5 ranges and the selection.
func TestRange(t *testing.T) {
	p := loadPage(t, 800, 600)
	var got []string
	evalTo(t, p, `
		document.body.innerHTML = '<div id=a><p>one <b>two</b> three</p><p>four <i>five</i></p></div>';
		const a = document.getElementById("a"), html = (n) => { const d = document.createElement("div"); d.appendChild(n); return d.innerHTML; };
		const name = (f) => { try { f(); return "ok"; } catch (e) { return e.name; } };
		const out = [];
		const [p1, p2] = a.children;
		const r = document.createRange();
		r.setStart(p1.firstChild, 2); r.setEnd(p2.lastChild.firstChild, 3);
		out.push(r.toString(), r.commonAncestorContainer.id, html(r.cloneContents()));
		out.push(r.comparePoint(p1.firstChild, 1), r.comparePoint(p1, 1), r.comparePoint(p2, 2), r.isPointInRange(p2, 0), r.intersectsNode(p1));
		const s = document.createRange(); s.selectNode(p2);
		out.push(r.compareBoundaryPoints(Range.START_TO_START, s), r.compareBoundaryPoints(Range.END_TO_END, s), r.compareBoundaryPoints(Range.START_TO_END, s));
		out.push(html(r.extractContents()), a.innerHTML, r.collapsed, r.startContainer === a, r.startOffset);
		r.insertNode(document.createElement("hr"));
		out.push(a.innerHTML, r.toString(), r.startOffset, r.endOffset);
		const w = document.createRange(); w.setStart(p1.firstChild, 1); w.setEnd(p1.firstChild, 2);
		w.surroundContents(document.createElement("u"));
		out.push(p1.innerHTML);
		w.setStart(p2, 0); out.push(w.collapsed);
		out.push(name(() => w.setStart(p1, 9)), name(() => w.selectNode(document)), name(() => new AbstractRange()), name(() => new StaticRange({})));
		const sel = getSelection(); sel.selectAllChildren(p1);
		out.push(sel.toString(), sel.type, sel.rangeCount, document.getSelection() === sel);
		sel.setBaseAndExtent(p2, 1, p1, 0); out.push(sel.direction, sel.anchorNode === p2, sel.containsNode(p1.firstChild));
		sel.removeAllRanges(); out.push(sel.rangeCount, name(() => sel.getRangeAt(0)));
		return out.map(String);`, &got)
	want := []string{"e two threefour fiv", "a", "<p>e <b>two</b> three</p><p>four <i>fiv</i></p>",
		"-1", "0", "1", "true", "true", "-1", "-1", "1",
		"<p>e <b>two</b> three</p><p>four <i>fiv</i></p>", "<p>on</p><p><i>e</i></p>", "true", "true", "1",
		"<p>on</p><hr><p><i>e</i></p>", "", "1", "2", "<p>o<u>n</u></p>"[3 : len("<p>o<u>n</u></p>")-4], "true",
		"IndexSizeError", "InvalidNodeTypeError", "TypeError", "TypeError",
		"on", "Range", "1", "true", "backward", "true", "true", "0", "IndexSizeError"}
	for i := range max(len(got), len(want)) {
		if i >= len(got) || i >= len(want) || got[i] != want[i] {
			t.Fatalf("%d: got %q\nwant %q", i, got, want)
		}
	}
}

// TestRangeRects checks CSSOM View's rectangles of ranges.
func TestRangeRects(t *testing.T) {
	p := loadPage(t, 800, 600)
	var got [][]float64
	evalTo(t, p, `
		document.body.innerHTML = '<p id=a style="margin:0;width:400px;font-size:20px">  hello   big <b>bold</b> world</p><p id=w style="width:60px">many words that wrap here</p><img style="display:block;width:30px;height:10px">';
		const q = (n) => Array.from(n.getClientRects(), (r) => [r.x, r.y, r.width, r.height]).flat();
		const a = document.getElementById("a"), r = document.createRange(), out = [];
		r.selectNodeContents(a); out.push(q(r));
		r.setStart(a.firstChild, 0); r.setEnd(a.firstChild, 7); out.push(q(r));
		r.setStart(a.firstChild, 7); r.setEnd(a.firstChild, 13); out.push(q(r));
		out.push(q(a.querySelector("b")));
		r.selectNodeContents(document.getElementById("w")); out.push(q(r));
		r.selectNode(document.querySelector("img")); out.push(q(r));
		const b = r.getBoundingClientRect(); out.push([b.width, b.height]);
		r.setStart(a.firstChild, 0); r.collapse(true); r.setEnd(a.firstChild, 1); out.push(q(r));
		return out;`, &got)
	// As in Chrome, all has the box of <b> and the text in it.
	all, hello, big, bold := got[0], got[1], got[2], got[3]
	if len(all) != 16 || len(hello) != 4 || len(big) != 4 {
		t.Fatalf("rectangles: %v", got)
	}
	if all[0] != hello[0] || hello[2] <= 20 || hello[3] < 15 || !slices.Equal(all[4:8], bold) || all[8] != bold[0] {
		t.Errorf("hello and bold: %v", got[:4])
	}
	if big[0] < hello[0]+hello[2] || math.Abs(big[0]+big[2]-(all[0]+all[2])) > 1 {
		t.Errorf("big: %v", got[:4])
	}
	if n := len(got[4]); n < 12 || n%4 != 0 || got[4][5] <= got[4][1] {
		t.Errorf("wrapped: %v", got[4])
	}
	if !slices.Equal(got[5][2:], []float64{30, 10}) || !slices.Equal(got[6], []float64{30, 10}) {
		t.Errorf("image: %v %v", got[5], got[6])
	}
	if len(got[7]) != 0 {
		t.Errorf("white space: %v", got[7])
	}
}
