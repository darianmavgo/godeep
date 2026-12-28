package devtools

import (
	"cmp"
	"fmt"
	"image"
	"slices"
	"testing"
	"time"
)

// What a thread does at a time lies one in the other. The Performance panel leaves out an
// event that begins in another and ends after it: once compiling seemed to begin before its
// task, so the page's first script wasn't in the summary.
func TestRecordingNests(t *testing.T) {
	js := `function busy(n) { const e = performance.now() + n; while (performance.now() < e); } busy(4);
addEventListener("load", () => { busy(2); Promise.resolve().then(() => busy(1)) });
let n = 0; const id = setInterval(() => { l.append("x"); l.offsetWidth; busy(1); if (++n > 9) clearInterval(id) }, 5);
eval("function late() { busy(1) } late()"); requestAnimationFrame(() => busy(1))`
	files := map[string]string{"/": `<!doctype html><link rel=stylesheet href=a.css><p id=l>text`, "/a.css": "p { color: red }", "/w.js": `const e = performance.now() + 5; while (performance.now() < e); postMessage(1)`}
	for i := range 6 {
		files["/"] += fmt.Sprintf(`<script src=%d.js></script><p>more`, i)
		files[fmt.Sprintf("/%d.js", i)] = fmt.Sprintf("{ %s }\n//%d", js, i)
	}
	files["/"] += `<script>new Worker("w.js")</script>`
	at := site(t, files)
	b := newTab(t, "about:blank")
	c := newTalker(t, b)
	c.must("Tracing.start", recordAll)
	b.Navigate(at + "/")
	img := image.NewNRGBA(image.Rect(0, 0, 800, 600))
	for end := time.Now().Add(400 * time.Millisecond); time.Now().Before(end); time.Sleep(3 * time.Millisecond) {
		b.page.RenderViewport(img, 1, nil)
		b.tick()
	}
	all := c.recording()
	if n := len(all["v8.compile"]); n < 7 {
		t.Fatalf("%d scripts are compiled", n)
	}
	type thread struct{ pid, tid int }
	by := map[thread][]traced{}
	for _, l := range all {
		for _, e := range l {
			if e.Ph == "X" {
				by[thread{e.PID, e.TID}] = append(by[thread{e.PID, e.TID}], e)
			}
		}
	}
	for th, l := range by {
		slices.SortFunc(l, func(a, b traced) int { return cmp.Or(cmp.Compare(a.TS, b.TS), cmp.Compare(b.Dur, a.Dur)) })
		var in []traced
		for _, e := range l {
			for len(in) > 0 && in[len(in)-1].TS+in[len(in)-1].Dur <= e.TS {
				in = in[:len(in)-1]
			}
			if len(in) > 0 {
				if o := in[len(in)-1]; e.TS+e.Dur > o.TS+o.Dur {
					t.Errorf("thread %d: %s begins in %s, and ends %v µs after it", th.tid, e.Name, o.Name, e.TS+e.Dur-o.TS-o.Dur)
					continue
				}
			}
			in = append(in, e)
		}
	}
}
