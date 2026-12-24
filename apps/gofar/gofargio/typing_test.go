package gofargio

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/cpurender"
	"gioui.org/io/key"
)

// typingPage is a page with a field, a lot of text and, with busy, scripts
// that take 8 ms of every animation frame.
func typingPage(busy bool) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><title>x</title><script>var loaded=1</script><body style="margin:0"><input id=in style="display:block;width:300px;height:30px">`)
	for i := range 300 {
		fmt.Fprintf(&b, `<div style="padding:4px;border-bottom:1px solid #ccc"><b>Row %d</b> <span>some text about the row</span> <a href="/%d">more</a></div>`, i, i)
	}
	if busy {
		b.WriteString(`<script>(function f(){const t=performance.now();while(performance.now()-t<8);requestAnimationFrame(f)})()</script>`)
	}
	return b.String()
}

func openTyping(t testing.TB, r *rig, busy bool) *Tab {
	tt := t.(*testing.T)
	w := open(tt, writeHTML(tt, "typing.html", typingPage(busy)))
	for range 3 {
		r.frame(16*time.Millisecond, w.webView)
	}
	r.router.Source().Execute(key.FocusCmd{Tag: &w.web.viewTag})
	r.click(20, 15)
	for i := 0; i < 50 && !w.web.typing(); i++ {
		r.frame(16*time.Millisecond, w.webView)
		w.takeBack(-1)
	}
	if !w.web.typing() {
		t.Fatal("the field didn't get the keyboard")
	}
	return w
}

// What is typed is in the picture of the frame that takes the key.
func TestTypedInTheSameFrame(t *testing.T) {
	r := newRig(image.Pt(800, 600))
	w := openTyping(t, r, false)
	r.router.Queue(key.EditEvent{Text: "m"})
	before := w.web.paints
	r.frame(16*time.Millisecond, w.webView)
	if w.web.away != nil || w.web.focused == nil || w.web.focused.Get("value") != "m" {
		t.Fatal("the key wasn't taken in the first frame")
	}
	if w.web.paints == before {
		t.Error("the frame shows the page as it was")
	}
}

// A page with nothing to do doesn't ask for frame after frame, and what a
// script posts later wakes the window.
func TestQuietPageLetsTheWindowRest(t *testing.T) {
	r := newRig(image.Pt(800, 600))
	w := openTyping(t, r, false)
	w.web.caretAt = r.now // its blinks are by the frames' clock too
	for range 60 {        // the margin around the window is painted in pieces
		r.frame(16*time.Millisecond, w.webView)
	}
	select {
	case <-w.wake:
	default:
	}
	r.router.WakeupTime()
	r.frame(16*time.Millisecond, w.webView)
	select {
	case <-w.wake:
		t.Error("a frame of a quiet page asks for another at once")
	default:
	}
	if at, ok := r.router.WakeupTime(); !ok || at.Sub(r.now) < 50*time.Millisecond {
		t.Errorf("the next frame is wanted in %v (%v)", at.Sub(r.now), ok)
	}
	w.web.page.Runtime.Post(func() {})
	select {
	case <-w.wake:
	default:
		t.Error("a posted task didn't wake the window")
	}
}

// TestTypingSpeed prints how long a key takes from the queue to the picture
// of the page at the size of the Mac's panel.
func TestTypingSpeed(t *testing.T) {
	waitLikeTheWindow(t)
	for _, busy := range []bool{false, true} {
		r := newRig(image.Pt(3456, 2000))
		w := openTyping(t, r, busy)
		var took []time.Duration
		for i := range 20 {
			r.frame(16*time.Millisecond, w.webView)
			want := strings.Repeat("m", i+1)
			t0 := time.Now()
			r.router.Queue(key.EditEvent{Text: "m"})
			for range 100 {
				r.frame(16*time.Millisecond, w.webView)
				if w.web.away == nil && w.web.focused != nil && w.web.focused.Get("value") == want {
					break
				}
			}
			took = append(took, time.Since(t0))
		}
		var sum time.Duration
		worst := time.Duration(0)
		for _, d := range took {
			sum, worst = sum+d, max(worst, d)
		}
		t.Logf("busy %v: %v on average, %v at worst", busy, sum/time.Duration(len(took)), worst)
	}
}

// What turns in a page is all that the window draws again.
func TestSpinnerDrawsOnlyItself(t *testing.T) {
	w := open(t, writeHTML(t, "spinner.html", `<!doctype html><title>x</title><style>@keyframes s{to{transform:rotate(360deg)}}</style>
		<body style="margin:0;height:3000px"><div style="position:absolute;left:300px;top:200px;width:40px;height:40px;box-sizing:border-box;border:4px solid #ddd;border-top-color:#1a73e8;border-radius:50%;animation:s 1s linear infinite"></div>`))
	r := newRig(image.Pt(1600, 1200))
	r.scale = 2
	b := image.Rectangle{Max: r.size}
	var d cpurender.Renderer
	drawn := 0
	for end := time.Now().Add(20 * time.Second); drawn < 10; {
		if time.Now().After(end) {
			t.Fatalf("it turned in only %d frames", drawn)
		}
		r.frame(16*time.Millisecond, w.webView)
		first := !w.web.cacheValid || w.web.paints == 0
		var got image.Rectangle
		d.Damage(b, &r.ops, func(r image.Rectangle) { got = got.Union(r) })
		if !first && !got.Empty() && w.web.away == nil && w.web.margin.hi > 0 {
			if around := image.Rect(570, 370, 710, 510); got.In(around) {
				drawn++
			} else if drawn > 0 {
				t.Fatalf("%v is drawn again, which is more than the spinner", got)
			}
		}
		time.Sleep(4 * time.Millisecond)
	}
}
