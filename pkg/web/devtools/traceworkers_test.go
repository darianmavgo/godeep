package devtools

import (
	"encoding/json"
	"image"
	"strings"
	"testing"
	"time"
)

// Workers have a thread of their own in a recording, with the functions that run there:
// one that ran before it, one that begins and ends in it, and one that is busy at its end.
func TestTracedWorkers(t *testing.T) {
	busy := `function spins(ms) { const end = performance.now() + ms; while (performance.now() < end); }
		onmessage = (e) => { spins(e.data); postMessage("done"); };`
	at := site(t, map[string]string{"/old.js": busy, "/new.js": busy, "/": `<script>
		window.said = [];
		const begin = (url) => { const w = new Worker(url); w.onmessage = () => said.push(url); return w; };
		const old = begin("/old.js");
		old.postMessage(1);
	</script>`})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	img := image.NewNRGBA(image.Rect(0, 0, 200, 100))
	wait := func(n int) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); len(strings.Fields(c.eval(`said.join(" ")`))) < n; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("only %s", c.eval(`said.join(" ")`))
			}
			b.page.RenderViewport(img, 1, nil)
			b.tick()
		}
	}
	wait(1)
	c.must("Tracing.start", strings.Replace(recordAll, `"-*"`, `"-*","disabled-by-default-v8.cpu_profiler"`, 1))
	c.asked(`old.postMessage(60); const young = begin("/new.js"); young.postMessage(60)`)
	wait(3)
	c.asked(`young.terminate(); old.postMessage(200)`)
	time.Sleep(50 * time.Millisecond)
	m := c.recording()

	threads := map[float64]string{}
	for _, e := range m["thread_name"] {
		if name := e.Args["name"]; name == "DedicatedWorker thread" {
			threads[float64(e.TID)] = ""
		}
	}
	for _, e := range m["TracingSessionIdForWorker"] {
		tid := e.data("workerThreadId").(float64)
		if _, ok := threads[tid]; !ok || e.data("frame") != c.s.FrameID() || e.data("workerId") == "" || float64(e.TID) != tid {
			t.Errorf("%+v isn't of %v", e, threads)
		}
		threads[tid] = strings.TrimPrefix(e.data("url").(string), at)
	}
	spun := map[string]bool{}
	for _, e := range m["ProfileChunk"] {
		if s, _ := json.Marshal(e.Args); strings.Contains(string(s), `"functionName":"spins"`) {
			spun[threads[float64(e.TID)]] = true
		}
	}
	if len(threads) != 2 || !spun["/old.js"] || !spun["/new.js"] || len(spun) != 2 {
		t.Errorf("threads %v, functions of %v", threads, spun)
	}
	asked, came := map[any]int{}, map[any]string{}
	for _, e := range m["SchedulePostMessage"] {
		asked[e.data("traceId")]++
	}
	for _, e := range m["HandlePostMessage"] {
		if asked[e.data("traceId")] != 1 {
			t.Errorf("%+v was never sent", e)
		}
		came[e.data("traceId")] = threads[float64(e.TID)]
	}
	from := map[string]int{}
	for _, name := range came {
		from[name]++
	}
	if len(asked) < 5 || from[""] != 2 || from["/new.js"] != 1 || from["/old.js"] < 1 {
		t.Errorf("sent %v, came %v", asked, from)
	}
	wait(4) // the worker that was busy goes on
	c.must("Tracing.start", recordAll)
	c.asked(`old.postMessage(30)`)
	wait(5)
	if m := c.recording(); len(m["TracingSessionIdForWorker"]) != 1 {
		t.Errorf("the second recording: %+v", m["TracingSessionIdForWorker"])
	}
}

// Messages between the windows of a page are told of on both sides.
func TestTracedFrameMessages(t *testing.T) {
	at := site(t, map[string]string{"/in": `<script>onmessage = (e) => parent.postMessage("pong", "*")</script>`,
		"/": `<iframe src="/in"></iframe><iframe></iframe><script>window.got = 0; onmessage = () => got++;</script>`})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	img := image.NewNRGBA(image.Rect(0, 0, 200, 100))
	turn := func(what, want string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); c.eval(`String(`+what+`)`) != want; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: %s, want %s", what, c.eval(`String(`+what+`)`), want)
			}
			b.page.RenderViewport(img, 1, nil)
			b.tick()
		}
	}
	turn(`frames[0].location.pathname + frames[0].document.readyState`, "/incomplete")
	c.must("Tracing.start", recordAll)
	c.asked(`frames[0].postMessage("ping", "*"); frames[1].onmessage = () => { window.postMessage("pong", "*"); }; frames[1].postMessage("ping", "*")`)
	turn(`got`, "2")
	m := c.recording()
	ids := map[any]int{}
	for _, e := range append(m["SchedulePostMessage"], m["HandlePostMessage"]...) {
		ids[e.data("traceId")]++
	}
	for id, n := range ids {
		if n != 2 {
			t.Errorf("%v came %d times", id, n)
		}
	}
	if len(ids) != 4 {
		t.Errorf("messages: %+v and %+v", m["SchedulePostMessage"], m["HandlePostMessage"])
	}
}

// A page that is left has the events for that in a recording, though no script
// hears of them, also a page in a frame.
func TestTracedLeaving(t *testing.T) {
	at := site(t, map[string]string{"/one": `<script>1</script>one`, "/two": `<script>1</script>two`,
		"/": `<iframe src="/one"></iframe><script>1</script>`})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	turn := func(path string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); c.eval(`frames[0].location.pathname + frames[0].document.readyState`) != path+"complete"; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("no " + path)
			}
			b.page.RenderViewport(image.NewNRGBA(image.Rect(0, 0, 200, 100)), 1, nil)
			b.tick()
		}
	}
	count := func(what string, want int) {
		t.Helper()
		n := map[any]int{}
		for _, e := range c.recording()["EventDispatch"] {
			n[e.data("type")]++
		}
		for _, typ := range []string{"beforeunload", "pagehide", "unload"} {
			if n[typ] != want {
				t.Errorf("%s: %d of %s, want %d", what, n[typ], typ, want)
			}
		}
	}
	turn("/one")
	c.must("Tracing.start", recordAll)
	c.asked(`document.querySelector("iframe").src = "/two"`)
	turn("/two")
	count("the frame", 1)
	c.must("Tracing.start", recordAll)
	b.page.Leave(false) // as the window does before it shows the next page
	count("the page and its frame", 2)
}
