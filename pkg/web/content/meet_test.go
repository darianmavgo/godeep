package content

import (
	"strings"
	"testing"
	"time"
)

// TestMeeting has observers look at what boxes hide, and SVG shapes and text
// at where they are.
func TestMeeting(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "http://a.test/", `<!doctype html><body style="margin:0">
<div id=box style="width:100px;height:100px;overflow:hidden"><div id=in style="width:100px;height:80px;margin-top:60px"></div></div>
<div id=pad style="width:50px;height:20px;padding:5px;border:1px solid;transform:scale(2)"></div>
<svg id=s width=100 height=50 viewBox="0 0 50 25" style="position:absolute;left:0;top:300px"><rect id=r x=5 y=5 width=10 height=10 /><text id=t x=10 y=20 font-size=10>abc</text></svg>
<script>const log = [];
new IntersectionObserver((l) => { for (const e of l) log.push(e.target.id + " " + e.intersectionRatio + " " + e.isIntersecting); }, { threshold: [0, 1] }).observe(document.getElementById("in"));
new ResizeObserver((l) => { for (const e of l) log.push(e.target.id + " " + [e.contentRect.x, e.contentRect.width, e.borderBoxSize[0].inlineSize]); }).observe(pad);
</script>`, Options{ViewportWidth: 800, ViewportHeight: 600, Settle: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.EvalV8(t.Context(), `const q = document.getElementById("r").getBoundingClientRect(), w = document.getElementById("t");
log.concat([q.x, q.y, q.width, q.height].join(), w.getBBox().width > 5, w.getNumberOfChars()).join(";")`)
	if err != nil {
		t.Fatal(err)
	}
	if want := "pad 5,50,62;in 0.5 true;10,310,20,20;true;3"; strings.Trim(got, `"`) != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
