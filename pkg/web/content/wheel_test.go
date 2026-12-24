package content

import "testing"

// What a page hears of the wheel. The lines are Chromium 162's, for the same page.
func TestWheelAsChromium(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html><style>body{margin:0}div{height:60px}#in,#ic{overflow:auto}.t{height:900px}</style>
		<div id=n>none</div><div id=t>told</div><div id=s>stops</div><div id=m>mousewheel</div><div id=h>handler</div><div id=in><div class=t id=inn>inner</div></div><div id=ic><div class=t id=icc>inner stops</div></div><div style="height:3000px"></div>
		<script>
			const L = [], say = (w) => (e) => L.push(w + " " + e.type + " " + e.constructor.name + " t=" + e.target.id + " " + [e.isTrusted, e.cancelable, e.bubbles, e.composed, e.deltaX, e.deltaY, e.deltaMode, e.wheelDelta, e.wheelDeltaX, e.wheelDeltaY, e.detail, e.which, e.button, e.buttons, e.movementX, e.shiftKey].join());
			t.addEventListener("wheel", say("told"), { passive: true });
			s.addEventListener("wheel", (e) => { say("stop")(e); e.preventDefault(); });
			m.addEventListener("mousewheel", (e) => { say("old")(e); e.preventDefault(); });
			h.onwheel = (e) => { say("on")(e); return false; };
			ic.addEventListener("wheel", (e) => { say("ic")(e); e.preventDefault(); }, { passive: false });
			const win = (e) => { say("win")(e); e.preventDefault(); };
		</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetViewport(800, 600)
	p.LayoutBox(800, nil)
	const can, cant = " true,true,true,true,0,100,0,-120,0,-120,0,0,0,0,0,false", " true,false,true,true,0,100,0,-120,0,-120,0,0,0,0,0,false"
	for _, c := range []struct {
		do    string
		y     float64
		how   WheelHeard
		goes  bool
		heard string
	}{
		{"", 30, WheelUnheard, true, ""},
		{"", 90, WheelTold, true, "told wheel WheelEvent t=t" + cant},
		{"", 150, WheelAsked, false, "stop wheel WheelEvent t=s" + can},
		{"", 210, WheelAsked, false, "old mousewheel WheelEvent t=m" + can},
		{"", 270, WheelAsked, false, "on wheel WheelEvent t=h" + can},
		{"", 330, WheelUnheard, true, ""},
		{"", 390, WheelAsked, false, "ic wheel WheelEvent t=icc" + can},
		{"addEventListener('wheel', win)", 30, WheelTold, true, "win wheel WheelEvent t=n" + cant},
		{"removeEventListener('wheel', win); document.body.addEventListener('wheel', win)", 30, WheelTold, true, "win wheel WheelEvent t=n" + cant},
		{"n.addEventListener('wheel', say('n'))", 30, WheelAsked, true, "n wheel WheelEvent t=n" + can + "|win wheel WheelEvent t=n" + can},
		{"document.body.removeEventListener('wheel', win); addEventListener('wheel', win, { passive: false })", 330, WheelAsked, false, "win wheel WheelEvent t=inn" + can},
		{"removeEventListener('wheel', win)", 330, WheelUnheard, true, ""},
	} {
		if _, err := p.EvalV8(t.Context(), c.do); err != nil {
			t.Fatal(err)
		}
		if how := p.HearsWheel(10, c.y); how != c.how {
			t.Errorf("%s at %v: heard %d, not %d", c.do, c.y, how, c.how)
		}
		res := p.WheelEvent(10, c.y, 0, 100, false)
		if got, _ := p.EvalV8(t.Context(), `L.splice(0).join("|")`); got != c.heard || res.Default != c.goes {
			t.Errorf("%s at %v: scrolls %v,\n%s, not\n%s", c.do, c.y, res.Default, got, c.heard)
		}
	}
	if res := p.WheelEvent(10, 150, 0, 100, true); !res.Default {
		t.Error("a script has stopped what had scrolled")
	}
}
