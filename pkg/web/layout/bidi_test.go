package layout

import (
	"strings"
	"testing"
)

// seen is the text of each line of the element id, piece by piece from left
// to right, and where the first line begins and ends.
func seen(t *testing.T, html, id string) (lines []string, x0, x1 float64) {
	t.Helper()
	root := layoutHTML(t, html, 800)
	b := root.ByID(id)
	if b == nil {
		t.Fatalf("no box for %s", id)
	}
	for i, ln := range b.Lines {
		var s []string
		for _, r := range ln.Runs {
			if strings.TrimSpace(r.Text) != "" {
				s = append(s, r.Text)
			}
		}
		lines = append(lines, strings.Join(s, "|"))
		if n := len(ln.Runs); i == 0 && n > 0 {
			x0, x1 = ln.Runs[0].X, ln.Runs[n-1].X+ln.Runs[n-1].W
		}
	}
	return lines, x0, x1
}

func TestTextToTheLeft(t *testing.T) {
	const page = `<!doctype html><body style="margin:0"><div id=a style="width:400px" `
	for _, c := range []struct{ html, want string }{
		{`>one שלום עולם two</div>`, "one|עולם|שלום|two"},
		{`dir=rtl>one שלום עולם two</div>`, "two|עולם|שלום|one"},
		{`dir=rtl>שלום one two</div>`, "one|two|שלום"},
		{`dir=rtl>שלום!</div>`, "שלום!"},
		{`>שלום!</div>`, "שלום|!"},
		{`>a <bdo dir=rtl>b c</bdo> d</div>`, "a|c|b|d"},
		{`>a <span style="unicode-bidi:bidi-override;direction:rtl">b c</span> d</div>`, "a|c|b|d"},
		{`><bdi>שם</bdi>: 3 posts</div>`, "שם|:|3|posts"},
		{`>שם: 3 posts</div>`, "3|שם:|posts"},
		{`dir=auto>שלום one</div>`, "one|שלום"},
		{`>plain (text) 12</div>`, "plain|(text)|12"},
	} {
		got, x0, x1 := seen(t, page+c.html, "a")
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("%s\n is %q, want %q", c.html, got, c.want)
		}
		if left := strings.HasPrefix(c.html, "dir"); left && x1 != 400 || !left && x0 != 0 {
			t.Errorf("%s is from %v to %v", c.html, x0, x1)
		}
	}
}

func TestBoxesToTheLeft(t *testing.T) {
	root := layoutHTML(t, `<!doctype html><body style="margin:0"><div dir=rtl style="width:400px;font:10px Arial">
		<div id=narrow style="width:100px;margin-inline-start:30px">x</div>
		<div style="display:flex"><div id=first style="width:50px">1</div><div id=second style="width:60px">2</div></div>
		<div style="display:grid;grid-template-columns:100px 200px"><div id=g1>1</div><div id=g2>2</div></div>
		<ul id=list style="margin:0"><li id=li>x</li></ul>
		<table style="border-spacing:0"><tr><td id=c1 style="width:40px;padding:0">1<td id=c2 style="width:70px;padding:0">2</table></div>
		<div id=other style="width:100px">x</div>`, 800)
	for id, want := range map[string]float64{"narrow": 270, "first": 350, "second": 290, "g1": 300, "g2": 100, "li": 0, "c1": 360, "c2": 290, "other": 0} {
		if b := root.ByID(id); b == nil || b.X != want {
			t.Errorf("%s is at %v, want %v", id, b, want)
		}
	}
	if li := root.ByID("li"); li.W != 360 || li.Children[len(li.Children)-1].X <= 360 {
		t.Errorf("the list item is %v wide and its bullet at %v", li.W, li.Children[len(li.Children)-1].X)
	}
}

func TestRangesOfTurnedText(t *testing.T) {
	root := layoutHTML(t, `<!doctype html><body style="margin:0"><p id=a style="margin:0;font:20px Arial">שלום עולם</p>`, 800)
	n := root.ByID("a").Node
	ix := NewIndex(root)
	all, first := ix.TextRects(n, 0, 8, 8), ix.TextRects(n, 0, 4, 8)
	if len(all) != 1 || len(first) != 1 || first[0].X <= all[0].X || first[0].X+first[0].W != all[0].X+all[0].W {
		t.Errorf("the first word is at %v of %v, not at its right end", first, all)
	}
}
