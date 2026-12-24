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
