package content

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

// TestAnchors places boxes by anchors. The places in testdata are Chromium
// 149's, in a window of 1262 by 804.
func TestAnchors(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the sizes are those of the fonts of Windows")
	}
	for _, name := range []string{"testdata/anchors1", "testdata/anchors2"} {
		page, err := os.ReadFile(name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		p, err := LoadHTML(t.Context(), "https://example.test/", string(page), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		p.SetViewport(1262, 804)
		said, err := p.EvalV8(t.Context(), `[...document.querySelectorAll(".t,.q")].map((e,i)=>{const r=e.getBoundingClientRect(),q=v=>Math.round(v*10)/10;return i+":"+[r.x,r.y,r.width,r.height].map(q)}).join(" ")`)
		got, want := strings.Fields(said), strings.Fields(string(data))
		if err != nil || len(got) != len(want) {
			t.Fatal(len(got), len(want), err)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s: %s, want %s", name, got[i], want[i])
			}
		}
	}
}

// TestAnchorsAfterScroll shows a popover far down a page, where there is room
// under its button only if the page's place counts, and moves the button.
func TestAnchorsAfterScroll(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html><style>body{margin:0;height:5000px}#b{position:absolute;top:2000px;left:100px;width:80px;height:30px;anchor-name:--b}
		#p{margin:0;border:0;padding:0;inset:auto;width:50px;height:60px;position-anchor:--b;top:anchor(bottom);left:anchor(left);position-try-fallbacks:flip-block}</style><div id=b></div><div popover id=p></div>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetViewport(1000, 800)
	got, err := p.EvalV8(t.Context(), `const r=[],at=()=>{const q=p.getBoundingClientRect();r.push([q.x,q.y].join())};
		// Chromium moves it with the next frame, so that its second answer is 100,230.
		scrollTo(0,1800);p.showPopover();at();scrollTo(0,1900);at();b.style.left="150px";at();p.hidePopover();scrollTo(0,1250);p.showPopover();at();
		r.push(CSS.supports("anchor-name: --a"),CSS.supports("top: anchor(bottom)"),CSS.supports("position-area: top left"),CSS.supports("position-area: top bottom"),CSS.supports("width: anchor-size(width)"),"positionAnchor" in document.body.style);r.join(" ")`)
	if want := "100,230 100,130 150,130 150,690 true true true false true true"; err != nil || got != want {
		t.Errorf("%q %v, want %q", got, err, want)
	}
}

// TestAnchorInPlacedBox has an anchor in a box that is out of the flow too.
func TestAnchorInPlacedBox(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html><style>body{margin:0}.w{position:absolute;width:300px;height:200px}
		.a{position:absolute;left:100px;bottom:0;width:50px;height:50px;anchor-name:--a}.t{position:absolute;width:20px;height:20px;position-anchor:--a;position-area:top}</style>
		<div class=w><i class=a></i><div class=t></div></div>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.EvalV8(t.Context(), `const r=document.querySelector(".t").getBoundingClientRect();r.x+","+r.y`)
	if err != nil || got != "115,130" {
		t.Errorf("%q %v, want 115,130", got, err)
	}
}
