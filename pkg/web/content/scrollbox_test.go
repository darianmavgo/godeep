package content

import (
	"strings"
	"testing"
	"time"
)

// What scripts see of a box that scrolls is what Chrome shows them.
func TestBoxScrolls(t *testing.T) {
	p := scripted(t, `<!doctype html><style>body{margin:0}
		#a{position:relative;height:100px;width:300px;overflow:auto;border:3px solid;padding:10px}
		#a>p{margin:0;height:50px} #s{position:sticky;top:5px;height:20px} #e{position:sticky;bottom:0;height:10px}
		</style><div id=a><p><p><div id=s></div><p><p id=four><p><p><p><div id=e></div></div><div style="height:3000px"></div>
		<script>
		var a = document.getElementById("a"), told = 0;
		a.addEventListener("scroll", () => told++);
		var top_ = id => document.getElementById(id).getBoundingClientRect().top;
		</script>`)
	for _, c := range [][2]string{
		{`[a.scrollHeight, a.clientHeight, a.offsetHeight].join()`, "400,120,126"},
		{`[top_("four"), top_("s"), top_("e")].join()`, "183,113,103"},
		{`a.scrollTop = 100; [a.scrollTop, top_("four"), top_("s"), top_("e")].join()`, "100,83,18,103"},
		{`document.getElementById("four").offsetTop + ""`, "180"},
		{`a.scrollTop = 1e6; [a.scrollTop, top_("e")].join()`, "280,103"},
		{`a.scrollTop = -5; a.scrollBy({top: 15}); a.scrollBy(0, 30); a.scrollTo({left: 4}); [a.scrollTop, a.scrollLeft].join()`, "45,0"},
		{`document.getElementById("four").scrollIntoView(); [a.scrollTop, scrollY, top_("four")].join()`, "180,3,0"},
		{`a.style.display = "none"; var was = a.scrollTop; a.style.display = ""; [was, a.scrollTop].join()`, "0,180"},
		{`a.style.height = "1000px"; var was = a.scrollTop; a.style.height = ""; [was, a.scrollTop].join()`, "0,0"},
		{`document.documentElement.scrollTop = 40; [document.documentElement.scrollTop, scrollY].join()`, "40,40"},
	} {
		got, err := p.EvalConsole(c[0])
		if err != nil || strings.Trim(got, `"`) != c[1] {
			t.Errorf("%s: %v %v, want %v", c[0], got, err, c[1])
		}
	}
	if _, err := p.EvalConsole(`a.scrollTop = 100; told = 0; scrollTo(0, 0)`); err != nil {
		t.Fatal(err)
	}
	p.Tick()
	if got, _ := p.EvalConsole(`told + ""`); strings.Trim(got, `"`) != "1" {
		t.Errorf("%v scroll events, want 1", got)
	}

	// The wheel moves it until it is at its end, and then the page, but only
	// when it has been still.
	now := time.Now()
	if _, took := p.Wheel(50, 50, 0, 500, false, now); !took {
		t.Error("the wheel doesn't move the box")
	}
	if _, y := p.ScrollOffset(p.Doc.ByID("a")); y != 280 {
		t.Errorf("the wheel moved it to %v, want 280", y)
	}
	if _, took := p.Wheel(50, 50, 0, 50, false, now.Add(wheelRest/2)); !took {
		t.Error("the page goes on from the box")
	}
	if _, took := p.Wheel(50, 50, 0, 50, false, now.Add(3*wheelRest)); took {
		t.Error("the box at its end keeps the wheel")
	}
	if _, took := p.Wheel(50, 50, 0, -50, false, now.Add(6*wheelRest)); !took {
		t.Error("the wheel doesn't move the box back")
	}
	if _, err := p.EvalConsole(`a.style.overscrollBehavior = "contain"; a.scrollTop = 1e6; [a.scrollTop, getComputedStyle(a).overscrollBehavior].join()`); err != nil {
		t.Fatal(err)
	}
	p.Tick()
	if _, took := p.Wheel(50, 50, 0, 50, false, now.Add(9*wheelRest)); !took {
		t.Error("the page scrolls on from a box that keeps it to itself")
	}
}

func TestScrollIntoViewSkipsNonScrollContainer(t *testing.T) {
	p := scripted(t, `<!doctype html><style>body{margin:0}
		#shorts-container{height:300px;overflow-y:scroll;scroll-snap-type:y mandatory}
		#shorts-inner-container{height:300px;overflow:visible}
		.short{height:300px;scroll-snap-align:start;scroll-snap-stop:always}
		</style>
		<div id=shorts-container>
			<div id=shorts-inner-container>
				<div class=short id=s0></div>
				<div class=short id=s1></div>
				<div class=short id=s2></div>
			</div>
		</div>
		<script>
		var sc = document.getElementById("shorts-container");
		var inner = document.getElementById("shorts-inner-container");
		var s0 = document.getElementById("s0");
		var s1 = document.getElementById("s1");
		</script>`)
	now := time.Now()
	if p.CanScroll(p.Doc.ByID("shorts-inner-container")) {
		t.Fatal("overflow:visible inner wrapper reported CanScroll=true")
	}
	if !p.CanScroll(p.Doc.ByID("shorts-container")) {
		t.Fatal("overflow-y:scroll container reported CanScroll=false")
	}
	if p.Glide(p.Doc.ByID("shorts-inner-container"), 0, 200) {
		t.Fatal("Glide succeeded on overflow:visible inner wrapper")
	}
	for _, behavior := range []string{"instant", "smooth"} {
		if _, err := p.EvalConsole(`sc.scrollTop = 0; window.scrollTo(0, 0)`); err != nil {
			t.Fatal(err)
		}
		now = rests(p, now)
		if _, err := p.EvalConsole(`s1.scrollIntoView({behavior: "` + behavior + `", block: "nearest", inline: "center"})`); err != nil {
			t.Fatal(err)
		}
		now = rests(p, now)
		got, err := p.EvalConsole(`[sc.scrollTop, inner.scrollTop, window.scrollY].join()`)
		if err != nil || strings.Trim(got, `"`) != "300,0,0" {
			t.Errorf("%s down: got %v (err %v), want 300,0,0", behavior, got, err)
		}
		if _, err := p.EvalConsole(`s0.scrollIntoView({behavior: "` + behavior + `", block: "nearest", inline: "center"})`); err != nil {
			t.Fatal(err)
		}
		now = rests(p, now)
		got, err = p.EvalConsole(`[sc.scrollTop, inner.scrollTop, window.scrollY].join()`)
		if err != nil || strings.Trim(got, `"`) != "0,0,0" {
			t.Errorf("%s up: got %v (err %v), want 0,0,0", behavior, got, err)
		}
	}
	if _, err := p.EvalConsole(`inner.scrollTo({top: 200, behavior: "smooth"})`); err != nil {
		t.Fatal(err)
	}
	now = rests(p, now)
	if got, err := p.EvalConsole(`inner.scrollTop + ""`); err != nil || strings.Trim(got, `"`) != "0" {
		t.Errorf("inner.scrollTo moved non-scroll container to %v (err %v)", got, err)
	}
}
