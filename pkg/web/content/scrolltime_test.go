package content

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
)

// The opacities are Chrome's, for each place that the boxes are scrolled to.
func TestAnimationsFollowScrolling(t *testing.T) {
	p := loadHTML(t, `
<!DOCTYPE html><html><head><style>
body{margin:0}
@keyframes fade{from{opacity:0}to{opacity:1}}
@keyframes grow{from{width:100px}to{width:200px}}
.scope{timeline-scope:--row;position:relative;width:300px}
.row{scroll-timeline:--row inline;overflow:auto hidden;width:300px;height:50px;white-space:nowrap}
.row i{display:inline-block;width:1000px;height:30px}
.a{height:10px;animation:fade linear both;animation-timeline:--row}
#a1{animation-range:0 100px}
#a2{animation-range:0 100px;animation-direction:reverse}
#a3{animation-range:calc(100% - 100px) 100%}
#a4{animation-range:25% 75%}
#a5{animation-fill-mode:none;animation-range:200px 300px}
.col{overflow-y:scroll;height:100px;width:200px;position:relative}
.col div{height:50px}
#self{animation:fade linear;animation-timeline:scroll(self);height:60px;overflow:auto;width:80px}
#self p{height:300px;margin:0}
#near{animation:fade linear;animation-timeline:scroll()}
#root{animation:grow linear;animation-timeline:scroll(root);height:10px}
#view{animation:fade linear both;animation-timeline:view()}
#entry{animation:fade linear both;animation-timeline:view();animation-range:entry}
#cont{animation:fade linear both;animation-timeline:view();animation-range:contain}
#exit{animation:fade linear both;animation-timeline:view();animation-range:exit 0% exit 100%}
#cover{animation:fade linear both;animation-timeline:view();animation-range:cover 10% cover 60%}
#inset{animation:fade linear both;animation-timeline:view(20px 10px)}
#none{animation:fade linear both;animation-timeline:--nobody;}
#stuck{animation:fade linear both;animation-timeline:scroll(self);height:10px;overflow:auto}
#time{animation:fade 1000s linear both;animation-timeline:auto}
.vt{view-timeline:--it}
#named{animation:fade linear both;animation-timeline:--it}
#order{animation-timeline:--row;animation:fade 100s linear both}
</style></head><body>
<div class=scope><div class=row id=row><i></i></div><div class=a id=a1></div><div class=a id=a2></div><div class=a id=a3></div><div class=a id=a4></div><div class=a id=a5></div></div>
<div class=col id=col><div style="height:120px"></div><div id=near></div><div id=view></div><div id=entry></div><div id=cont></div><div id=exit></div><div id=cover></div><div id=inset></div><div class=vt><b id=named style="display:block;height:5px"></b></div><div style="height:400px"></div></div>
<div id=self><p></p></div><div id=root></div><div id=none>x</div><div id=stuck></div><div id=time></div><div id=order></div>
<div style="height:3000px"></div></body></html>
`)
	defer p.Close()
	ctx := context.Background()
	p.SetViewport(1024, 768)
	p.SetPixelRatio(1.25) // as the window had that the numbers are from
	frame := func() {
		p.LayoutBox(1024, nil)
		p.Tick()
		p.LayoutBox(1024, nil)
	}
	frame()
	check := func(what, ids, want string) {
		t.Helper()
		frame()
		v, _ := p.EvalV8(ctx, `"`+ids+`".split(" ").map(i=>+(+getComputedStyle(document.getElementById(i)).opacity).toFixed(3)).join(" ")`)
		got, exp := strings.Fields(fmt.Sprint(v)), strings.Fields(want)
		if len(got) != len(exp) {
			t.Fatalf("%s: %v, want %s", what, v, want)
		}
		for i := range got {
			var a, b float64
			fmt.Sscan(got[i], &a)
			fmt.Sscan(exp[i], &b)
			if math.Abs(a-b) > 0.006 { // that window had borders of 0.8 px
				t.Errorf("%s: %v, want %s", what, v, want)
				return
			}
		}
	}
	for _, c := range []struct {
		x    int
		want string
	}{{0, "0 1 0 0 1"}, {50, "0.504 0.496 0 0 1"}, {175, "1 0 0 0.001 1"}, {250, "1 0 0 0.215 0.504"}, {350, "1 0 0 0.501 1"}, {650, "1 0 0.504 1 1"}, {700, "1 0 1 1 1"}} {
		_, _ = p.EvalV8(ctx, fmt.Sprintf("row.scrollLeft=%d", c.x))
		check(fmt.Sprint("row at ", c.x), "a1 a2 a3 a4 a5", c.want)
	}
	for _, c := range []struct {
		y    float64
		want string
	}{{0, "0 0 0 0 0 0 0 0"}, {100, "0.122 0.2 0 0 0 0 0 0"}, {130.4, "0.159 0.403 0.208 0 0 0 0 0"}, {170.4, "0.208 0.669 1 0 0 0 0 0"},
		{230.4, "0.281 1 1 0.208 0 0 0 0"}, {300, "0.366 1 1 1 0 0.2 0 0"}, {400, "0.488 1 1 1 1 1 0.583 0.2"}, {460, "0.561 1 1 1 1 1 1 0.6"}, {800, "0.976 1 1 1 1 1 1 1"}} {
		_, _ = p.EvalV8(ctx, fmt.Sprintf("col.scrollTop=%v", c.y))
		check(fmt.Sprint("column at ", c.y), "near view entry cont exit cover inset named", c.want)
	}
	for _, c := range []struct {
		y    int
		want string
	}{{0, "0"}, {60, "0.25"}, {120, "0.5"}, {240, "1"}} {
		_, _ = p.EvalV8(ctx, fmt.Sprintf("document.getElementById('self').scrollTop=%d", c.y))
		check(fmt.Sprint("itself at ", c.y), "self", c.want)
	}
	check("without a line", "none stuck", "1 1")
	p.ScrollTo(0, 500)
	frame()
	evals(t, p, [][2]string{
		{"Math.abs(parseFloat(getComputedStyle(root).width)-(100+100*500/(document.documentElement.scrollHeight-innerHeight)))<0.1", "true"},
		{`(c=>[c('a1','animationTimeline'),c('a1','animationRange'),c('a3','animationRangeStart'),c('a3','animationRangeEnd'),c('entry','animationRange'),c('exit','animationRange'),c('cover','animationRange'),c('self','animationTimeline'),c('root','animationTimeline'),c('inset','animationTimeline'),c('row','scrollTimeline'),c('row','scrollTimelineAxis'),c('order','animationTimeline'),c('self','animationDuration')].join(' | '))((i,p)=>getComputedStyle(document.getElementById(i))[p])`,
			"--row | 0px 100px | calc(100% - 100px) | 100% | entry | exit | cover 10% cover 60% | scroll(self) | scroll(root) | view(20px 10px) | --row inline | inline | auto | auto"},
		{`['animation-timeline: scroll()','animation-range: 0 1px','timeline-scope: --a','view-timeline: --a','scroll-timeline: --a x','animation-range: entry 10% exit','animation-timeline: foo','animation-timeline: view(20px 10px inline)','animation-range: foo 10%'].map(s=>+CSS.supports(s)).join('')`, "111111010"},
	})
}
