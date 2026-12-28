package gomiumgio

import (
	"bytes"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/css"
)

const motionPage = `<!doctype html><title>x</title><style>
	body { margin: 0; font: 14px sans-serif; height: 1500px } .b { width: 120px; height: 60px; background: #48c; color: #fff; margin: 10px }
	@keyframes spin { to { transform: rotate(360deg) } } @keyframes pulse { 50% { opacity: .2; background-color: #c40 } }
	@keyframes grow { from { width: 40px } to { width: 300px } } @keyframes in { from { opacity: 0; transform: translateY(40px) } }
	#slide { transition: transform .5s linear } .on #slide { transform: translateX(400px) }
	#turn { transition: transform .5s } .on #turn { transform: rotate(30deg) scale(1.5) }
	#fade { transition: opacity .5s, background-color .5s, border-radius .5s } .on #fade { opacity: .3; background-color: #0a0; border-radius: 20px }
	#spin { animation: spin 1s linear infinite; position: absolute; left: 500px; top: 20px } #pulse { animation: pulse .4s infinite }
	#in { animation: in .4s both } #under { position: absolute; left: 300px; top: 30px; background: #eee; width: 200px; height: 300px }
	#stuck { position: sticky; top: 5px } #stuck i { display: inline-block; animation: spin .7s linear infinite }
	#slide::after { content: ''; position: absolute; width: 20px; height: 20px; background: #000; animation: spin .6s linear infinite }
	#turn::before { content: 'before'; display: block; transition: transform .5s, opacity .4s; transform: scale(1) } .on #turn::before { transform: scale(2) translateX(10px); opacity: .5 }
	circle { transform-origin: center; animation: spin .7s linear infinite } path { transition: fill .4s, transform .4s } .on path { fill: #c00; transform: translate(5px, 3px) }
	#pulse::before { content: 'in a line '; animation: pulse .1s 2 }
	</style><body><div id=under>what is under the others</div><div class=b id=slide>slides <b>along</b> <input value=field></div>
	<div class=b id=turn>turns</div><div class=b id=fade>fades <img alt=x></div><div class=b id=spin>spins</div>
	<svg width=40 height=40 viewBox="0 0 40 40"><circle cx=20 cy=20 r=15 fill=none stroke=#808 stroke-width=4 stroke-dasharray="20 10"/></svg>
	<svg style="display: block" width=30 height=30><g><path d="M2 2h20v20z"/></g></svg>
	<div class=b id=stuck>sticks <i>round</i></div><div class=b id=pulse>pulses</div><div class=b id=in>comes in</div>GROW`

// Only what moves is painted again, and the picture is the same as if all of
// the page had been.
func TestMotionIsPaintedInParts(t *testing.T) {
	w := open(t, writeHTML(t, "motion.html", strings.ReplaceAll(motionPage, "GROW", "")))
	r := newRig(image.Pt(800, 600))
	r.scale = 1.25
	frame := func() {
		t.Helper()
		r.frame(16*time.Millisecond, w.webView)
		if w.web.away != nil {
			w.takeBack(-1)
		}
	}
	for range 3 {
		frame()
	}
	p := w.web.page
	if err := p.Eval(`document.body.className = "on"`, "on"); err != nil {
		t.Fatal(err)
	}
	parts, between, same := 0, 0, 0
	for end := time.Now().Add(900 * time.Millisecond); time.Now().Before(end); time.Sleep(3 * time.Millisecond) {
		if parts == 20 {
			w.web.scrollY = 100
		}
		paints := w.web.paints
		frame()
		if w.web.paints == paints {
			parts++
		}
		if x, _, _, _, _ := p.Rect(p.Doc.ByID("slide")); x > 20 && x < 400 {
			between++
		}
		if w.web.dirtyPaint || !w.web.cacheValid || len(w.web.moved) > 0 {
			continue // the page has gone on since
		}
		top := w.web.cacheScrollY
		whole := image.NewNRGBA(image.Rect(0, top, 800, top+600))
		p.RenderViewport(whole, 1.25, w.web.focused)
		same++
		if !bytes.Equal(whole.Pix, w.web.cacheImg.Pix) {
			for i := range whole.Pix {
				if d := int(whole.Pix[i]) - int(w.web.cacheImg.Pix[i]); d < -2 || d > 2 {
					t.Fatalf("after %d parts the pixel %d, %d is %d, painted as a whole %d", parts, i%whole.Stride/4, i/whole.Stride, w.web.cacheImg.Pix[i], whole.Pix[i])
				}
			}
		}
	}
	if parts < 10 || between < 5 || same < 10 {
		t.Errorf("%d frames painted parts, %d showed the slide on its way and %d were compared", parts, between, same)
	}
	if x, _, _, _, _ := p.Rect(p.Doc.ByID("slide")); math.Abs(x-410) > 0.01 {
		t.Errorf("the slide ends at %v, want 410", x)
	}
}

// What moves gets a frame when it needs one, and nothing else does.
func TestMotionAsksForItsFrames(t *testing.T) {
	waitLikeTheWindow(t)
	for name, c := range map[string]struct {
		style       string
		least, most int // frames in half a second
	}{
		"still":          {"", 0, 6},
		"spins":          {"animation: spin 1s linear infinite", 15, 40},
		"::after spins":  {"} #a::after { content: ''; display: block; width: 9px; height: 9px; animation: spin 1s linear infinite", 15, 40},
		"hidden ::after": {"} #a::after { content: ''; display: block; width: 9px; height: 9px; visibility: hidden; animation: spin 1s linear infinite", 0, 8},
		"a shape spins":  {"} @keyframes dash { to { stroke-dashoffset: 40; stroke: red } } circle { animation: spin 1s linear infinite, dash 1s infinite; transform-origin: center", 15, 40},
		"out of view":    {"animation: spin 1s linear infinite; margin-top: 3000px", 0, 8},
		"hidden":         {"animation: spin 1s linear infinite; visibility: hidden", 0, 8},
		"paused":         {"animation: spin 1s linear infinite paused", 0, 6},
		"has ended":      {"animation: spin .1s forwards", 0, 6},
	} {
		w := open(t, writeHTML(t, "x.html", `<!doctype html><title>x</title><style>@keyframes spin { to { transform: rotate(360deg) } }
			#a { width: 50px; height: 50px; background: red; `+c.style+` }</style><div id=a></div>`+map[bool]string{true: "<svg width=40 height=40 viewBox='0 0 40 40'><circle cx=20 cy=20 r=15 fill=none stroke=blue stroke-width=4 stroke-dasharray='20 10'/></svg>"}[name == "a shape spins"]+``))
		r := newRig(image.Pt(400, 300))
		frames := 0
		run := func(d time.Duration) {
			frames = 0
			for end := time.Now().Add(d); time.Now().Before(end); frames++ {
				r.now = time.Now()
				r.ops.Reset()
				w.webView(r.gtx())
				r.router.Frame(&r.ops)
				wait := time.Until(end)
				if at, ok := r.router.WakeupTime(); ok {
					wait = min(wait, time.Until(at))
				}
				select {
				case <-w.wake:
				case <-time.After(wait):
				}
			}
		}
		run(700 * time.Millisecond)
		run(500 * time.Millisecond)
		if frames < c.least || frames > c.most {
			t.Errorf("%s: %d frames in half a second, want %d to %d", name, frames, c.least, c.most)
		}
	}
}

// With the setting on, what would move is at its end at once.
func TestReducedMotionSetting(t *testing.T) {
	defer css.SetReducedMotion(false)
	st := settings.Open(memfs.New("GODEEPDATA"))
	if err := pageTable(st).Put(t.Context(), "pages", pagePrefs{ReduceMotion: true}); err != nil {
		t.Fatal(err)
	}
	w := openWithStore(t, st, writeHTML(t, "x.html", `<!doctype html><title>x</title><style>#a { transition: transform 5s } .on { transform: translateX(300px) }</style><div id=a>x</div><script>a.offsetWidth; a.className = "on"</script>`))
	r := newRig(image.Pt(800, 600))
	for range 5 {
		r.frame(16*time.Millisecond, w.webView)
		w.takeBack(-1)
	}
	if x, _, _, _, _ := w.web.page.Rect(w.web.page.Doc.ByID("a")); x != 308 {
		t.Errorf("the box is at %v, want 308 at once", x)
	}
}

// What moves does so too in a window that was there while the page loaded,
// and has shown it before its scripts ran.
func TestMotionInANewWindow(t *testing.T) {
	waitLikeTheWindow(t)
	const spin = "animation: spin 1s linear infinite"
	for name, c := range map[string]struct {
		style, body string
		moves       bool
	}{
		"only listens":  {spin, "", true},
		"scripts":       {spin, "<script>setTimeout(() => 0, 1)</script>", true},
		"slow script":   {spin, "<script>for (let t = Date.now(); Date.now() - t < 300;);</script>", true},
		"::before":      {"} #a::before { content: 'x'; display: block; " + spin, "<script>1</script>", true},
		"a transition":  {"transition: transform 9s linear", "<script>setTimeout(() => { a.style.transform = 'rotate(300deg)' }, 100)</script>", true},
		"it is stopped": {spin, "<script>a.style.animation = 'none'</script>", false},
		"still":         {"", "<script>1</script>", false},
	} {
		t.Run(name, func(t *testing.T) {
			var closed bool
			win := New(theme(), localOptions(&closed), writeHTML(t, "x.html", `<!doctype html><title>x</title><style>@keyframes spin { to { transform: rotate(360deg) } }
				#a { width: 50px; height: 50px; background: red; `+c.style+` }</style><div id=a></div><script>
				window.begun = 0; addEventListener('animationstart', () => begun++)</script>`+c.body))
			defer win.Closed()
			w := win.tab()
			r := newRig(image.Pt(500, 400))
			run := func(d time.Duration, until func() bool) (frames int) {
				for end := time.Now().Add(d); time.Now().Before(end) && !until(); frames++ {
					r.now = time.Now()
					r.ops.Reset()
					win.Frame(r.gtx())
					r.router.Frame(&r.ops)
					wait := time.Until(end)
					if at, ok := r.router.WakeupTime(); ok {
						wait = min(wait, time.Until(at))
					}
					select {
					case <-w.wake:
					case <-time.After(wait):
					}
				}
				return frames
			}
			run(20*time.Second, func() bool { return w.web.page != nil && !w.loading })
			never := func() bool { return false }
			run(time.Second, never)
			frames := run(500*time.Millisecond, never)
			if c.moves != (frames >= 12) {
				t.Errorf("%d frames in half a second, moves: %v", frames, c.moves)
			}
			if w.web.away != nil {
				w.takeBack(-1)
			}
			if want := map[bool]string{true: "1", false: "0"}[c.moves && name != "a transition"]; true {
				if err := w.web.page.Eval("if (begun != "+want+") throw begun", "begun"); err != nil {
					t.Errorf("animationstart, want %s: %v", want, err)
				}
			}
		})
	}
}
