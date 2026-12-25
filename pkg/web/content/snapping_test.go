package content

import (
	"context"
	"fmt"
	"testing"
	"time"
)

const snapPage = `<!DOCTYPE html><style>body{margin:0}
#s{width:300px;height:100px;overflow:auto;scroll-snap-type:x mandatory;white-space:nowrap;font-size:0}
.c{display:inline-block;width:300px;height:100px;scroll-snap-align:start}</style>
<div id=s><div class=c id=a></div><div class=c id=b></div><div class=c id=c></div><div class=c id=d></div></div>`

const snapListens = `<script>window.told=[];for(const k of ["scrollsnapchanging","scrollsnapchange","scrollend"])s.addEventListener(k,(e)=>told.push(k+(e.snapTargetInline?" "+e.snapTargetInline.id:"")))</script>`

func snapLoad(t *testing.T, html string) *Page {
	t.Helper()
	p, err := LoadHTMLWithOptions(context.Background(), "http://x.test/", html, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	p.Tick()
	return p
}

// rests lets the time go by until nothing scrolls.
func rests(p *Page, now time.Time) time.Time {
	for range 200 {
		now = now.Add(16 * time.Millisecond)
		p.StepWheel(0.3)
		p.tellScrolled(now)
	}
	return now
}

// What scripts scroll comes to rest at once where it snaps, and the page is told.
func TestSnapByScript(t *testing.T) {
	p := snapLoad(t, snapPage+snapListens)
	for _, c := range [][2]string{
		{"s.scrollTo(320,0), s.scrollLeft", "300"},
		{"s.scrollLeft=460, s.scrollLeft", "600"},
		{"s.scrollBy(-10,0), s.scrollLeft", "300"},
		{"s.scrollBy({left:10}), s.scrollLeft", "600"},
		{"a.style.width='500px', s.scrollLeft", "800"}, // it stays at the same card
	} {
		if v, err := p.Runtime.EvalValue(c[0], "test"); err != nil || v != c[1] {
			t.Errorf("%s: %s %v, want %s", c[0], v, err, c[1])
		}
	}
	rests(p, time.Now())
	want := `"scrollsnapchange a,scrollsnapchanging b,scrollsnapchanging c,scrollsnapchanging b,scrollsnapchanging c,scrollsnapchange c,scrollend"`
	if v, _ := p.Runtime.EvalValue("told.join()", "test"); v != want && v != `"`+want[len(`"scrollsnapchange a,`):] {
		t.Errorf("events: %s", v)
	}
}

// A step of the wheel goes on to the next card, and a trackpad to the nearest,
// with and without scripts.
func TestSnapByHand(t *testing.T) {
	for _, html := range []string{snapPage, snapPage + snapListens} {
		p := snapLoad(t, html)
		s, now := p.Doc.ByID("s"), time.Now()
		for _, c := range []struct {
			dx     float64
			smooth bool
			want   float64
		}{{100, true, 300}, {100, true, 600}, {-100, true, 300}, {100, false, 300}, {200, false, 600}} {
			now = now.Add(time.Second)
			if _, took := p.Wheel(20, 20, c.dx, 0, c.smooth, now); !took {
				t.Fatal("the box takes no wheel")
			}
			now = rests(p, now)
			if at, _ := p.ScrollOffset(s); at != c.want {
				t.Errorf("scripts %v: %v leaves it at %v, want %v", p.Runtime != nil, fmt.Sprint(c), at, c.want)
			}
		}
	}
}

// What has scroll-initial-target shows until a script scrolls elsewhere.
func TestScrollInitialTarget(t *testing.T) {
	p := snapLoad(t, `<!DOCTYPE html><div id=s style="height:100px;overflow:auto"><div id=a style="height:500px"></div><div id=b style="height:40px;scroll-initial-target:nearest"></div><div style="height:900px"></div></div><script>window.s=document.getElementById("s")</script>`)
	for _, c := range [][2]string{{"s.scrollTop", "500"}, {"a.style.height='300px', s.scrollTop", "300"}, {"s.scrollTop=20, a.style.height='400px', s.scrollTop", "20"}} {
		if v, err := p.Runtime.EvalValue(c[0], "test"); err != nil || v != c[1] {
			t.Errorf("%s: %s %v, want %s", c[0], v, err, c[1])
		}
	}
}

// A link to something in a box that scrolls shows it there.
func TestFragmentInABox(t *testing.T) {
	p := snapLoad(t, `<!DOCTYPE html><body style="margin:0"><div id=s style="height:100px;overflow:auto"><div style="height:500px"></div><div id=b style="height:40px;scroll-margin:10px"></div><div style="height:900px"></div></div><div style="height:3000px"></div>`)
	y, ok := p.ScrollForFragment("b")
	if _, at := p.ScrollOffset(p.Doc.ByID("s")); !ok || at != 490 || y != 0 {
		t.Errorf("the box is at %v and the window at %v, %v", at, y, ok)
	}
}
