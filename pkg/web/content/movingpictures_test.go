package content

import (
	"encoding/base64"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/pic"
)

func dataOf(t *testing.T, name string) string {
	b, err := os.ReadFile("../../pic/testdata/moving/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return "data:image/" + name[strings.LastIndexByte(name, '.')+1:] + ";base64," + base64.StdEncoding.EncodeToString(b)
}

// The times are those of cc/trees/image_animation_controller_unittest.cc: each
// picture is shown for as long as it says, late ones are left out, and the last
// one stays when the picture has moved as often as it should.
func TestMovingClock(t *testing.T) {
	const ms = time.Millisecond
	at := func(c *movingClock, when time.Duration, want int) {
		t.Helper()
		if c.at(when); c.now != want {
			t.Errorf("at %v picture %d, want %d", when, c.now, want)
		}
	}
	three := []time.Duration{20 * ms, 30 * ms, 40 * ms}
	c := newMovingClock(&pic.Moving{Delays: three, Repeat: pic.Forever})
	at(&c, 0, 0)
	at(&c, 19*ms, 0)
	at(&c, 20*ms, 1)
	at(&c, 49*ms, 1)
	at(&c, 50*ms, 2)
	at(&c, 90*ms, 0)
	at(&c, 110*ms, 1)
	at(&c, 90*3*ms, 0) // it was out of sight for a while
	at(&c, (90*3+50)*ms, 2)
	at(&c, 10*time.Minute, 2) // for long: it goes on from there
	at(&c, 10*time.Minute+40*ms, 0)

	for repeat, plays := range map[int]int{0: 1, 1: 2, 2: 3, 3: 4} {
		c := newMovingClock(&pic.Moving{Delays: three, Repeat: repeat})
		at(&c, 0, 0)
		for i := range 5 {
			for j, s := range []time.Duration{0, 20, 50} {
				want := j
				if i >= plays {
					want = 2
				}
				at(&c, time.Duration(i)*90*ms+s*ms, want)
			}
		}
		if c.goesOn() {
			t.Errorf("%d repeats: it goes on", repeat)
		}
	}
	c = newMovingClock(&pic.Moving{Delays: []time.Duration{0, 10 * ms, 11 * ms}, Repeat: pic.Forever})
	if c.delays[0] != 100*ms || c.delays[1] != 100*ms || c.delays[2] != 11*ms {
		t.Errorf("short times are %v", c.delays)
	}
	// Out of sight for long in its first round, it begins again.
	c = newMovingClock(&pic.Moving{Delays: three, Repeat: 1})
	at(&c, 0, 0)
	at(&c, 20*ms, 1)
	at(&c, time.Second, 0)
}

func TestMovingPictures(t *testing.T) {
	gif, webp := dataOf(t, "animated.gif"), dataOf(t, "webp-animated-no-blend.webp")
	for name, script := range map[string]string{"scripts": "<script>1</script>", "no scripts": ""} {
		p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html><style>
			body { margin: 0 } div { height: 50px } #b { background: url(`+gif+`) } #c::before { content: ""; display: block; height: 20px; background: url(`+gif+`) }
			#far { margin-top: 3000px; background: url(`+webp+`) }</style>
			<img id=a src="`+gif+`" width=40 height=40><div id=b></div><div id=c></div><div id=far></div>`+script, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		p.ShowMotion()
		p.SetViewport(400, 300)
		tick := func(d time.Duration, until func() bool) bool {
			for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
				p.LayoutBox(400, nil)
				p.Tick()
				if until() {
					return true
				}
			}
			return false
		}
		m, _ := p.Replaced[p.Doc.ByID("a")].(*movingPicture)
		if m == nil {
			t.Fatalf("%s: the img has %T", name, p.Replaced[p.Doc.ByID("a")])
		}
		b, _ := p.Styles[p.Doc.ByID("b")].BG[0].Img.(*movingPicture)
		far, _ := p.Styles[p.Doc.ByID("far")].BG[0].Img.(*movingPicture)
		if b == nil || far == nil {
			t.Fatalf("%s: backgrounds don't move: %v %v", name, b, far)
		}
		p.TakeMoved()
		first := m.Now().At(3, 3)
		if !tick(5*time.Second, func() bool { return m.is == 1 && m.shown != nil }) {
			t.Fatalf("%s: the picture stands still", name)
		}
		if m.Now().At(3, 3) == first || m.Frame().At(3, 3) != first {
			t.Errorf("%s: shows %v, a canvas %v, first %v", name, m.Now().At(3, 3), m.Frame().At(3, 3), first)
		}
		if parts := p.TakeMoved(); len(parts) == 0 || len(parts) > 0 && !parts[0].In(image.Rect(-1, -1, 402, 122)) {
			t.Errorf("%s: painted again: %v", name, parts)
		}
		if !tick(5*time.Second, func() bool { return b.is == 1 }) {
			t.Errorf("%s: the background stands still", name)
		}
		if tick(300*time.Millisecond, func() bool { return far.clock.begun }) {
			t.Errorf("%s: one that is out of sight moves", name)
		}
		p.ScrollTo(0, 2990)
		if !tick(5*time.Second, func() bool { return far.is > 0 }) {
			t.Errorf("%s: it doesn't move in sight", name)
		}
		p.SetHidden(true)
		was := far.is
		if tick(1200*time.Millisecond, func() bool { return far.is != was }) {
			t.Errorf("%s: it moves in a hidden page", name)
		}
	}
}

// A background shows the same file as an img of the page.
func TestBackgroundAsImg(t *testing.T) {
	b, err := os.ReadFile("../../pic/testdata/moving/animated.png")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a.png" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(b)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><script>1</script><img src=a.png><div id=b style="background-image: url(a.png)">x</div>`))
	}))
	defer srv.Close()
	for _, async := range []bool{false, true} {
		p, err := LoadWithOptions(t.Context(), srv.URL, Options{AsyncImages: async})
		if err != nil {
			t.Fatal(err)
		}
		shown := func() bool { return p.Styles[p.Doc.ByID("b")].BG[0].Img != nil }
		for end := time.Now().Add(5 * time.Second); !shown() && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			p.LayoutBox(400, nil)
			p.Tick()
		}
		if !shown() {
			t.Errorf("async %v: the background has no picture", async)
		}
		p.Close()
	}
}
