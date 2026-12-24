package content

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Pages are told what moved under the eyes of the reader, as in Chromium: not
// what transforms and scrolling move.
func TestLayoutShift(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><style>body{margin:0}div{width:200px}</style><div id=top></div><div id=a style="height:50px;background:red">a<p style="margin:0">in it</p></div>
<div id=box style="height:40px;overflow:auto"><div id=in style="height:300px;background:blue"></div></div><script>
window.seen = []; new PerformanceObserver((l) => seen.push(...l.getEntries())).observe({ type: "layout-shift", buffered: true });
const el = (id) => document.getElementById(id);
</script>`))
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{ViewportWidth: 400, ViewportHeight: 300, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	step := func(script string) {
		t.Helper()
		if err := p.Runtime.Eval(script, "test"); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			pixels(p)
			time.Sleep(5 * time.Millisecond)
			p.Tick()
		}
	}
	time.Sleep(recentInput * time.Millisecond) // the size of the window was set
	step(`0`)
	step(`el("a").style.transform = "translateY(30px)"`)
	step(`el("a").style.transform = ""; el("box").scrollTop = 20`)
	step(`el("a").style.background = "green"`)
	evals(t, p, [][2]string{{`seen.length`, "0"}})
	step(`el("top").style.height = "20px"`)
	// 200 x 110 of 400 x 300 has moved by 20 of 400.
	evals(t, p, [][2]string{
		{`seen.length + " " + seen[0].value.toFixed(6) + seen[0].hadRecentInput + (seen[0] instanceof LayoutShift)`, "1 0.009167falsetrue"},
		{`seen[0].sources.map((s) => [s.node.id, s.previousRect.y, s.currentRect.y, s.currentRect.height]).join("|")`, "a,0,20,50|box,50,70,40"},
	})
	p.Press(10, 30, nil)
	step(`el("top").style.height = "50px"`)
	evals(t, p, [][2]string{{`seen.length + "" + seen[1].hadRecentInput + (seen[1].lastInputTime > 0)`, "2truetrue"}})
}

func TestCovered(t *testing.T) {
	for _, c := range []struct {
		rects [][4]float64
		want  float64
	}{
		{nil, 0},
		{[][4]float64{{0, 0, 10, 10}, {5, 5, 15, 15}}, 175},
		{[][4]float64{{0, 0, 10, 10}, {2, 2, 4, 4}, {20, 0, 21, 1}, {0, 0, 0, 0}}, 101},
	} {
		if got := covered(c.rects); got != c.want {
			t.Errorf("%v: %v, want %v", c.rects, got, c.want)
		}
	}
}
