package devtools

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	recording "github.com/darianmavgo/gomium/web/trace"
)

// TestNest has events that cross end where the next one begins, each thread by itself.
func TestNest(t *testing.T) {
	at := time.Unix(1000, 0)
	event := func(name string, thread, from, to int) recording.Event {
		return recording.Event{Name: name, Ph: "X", Process: 2, Thread: thread, At: at.Add(time.Duration(from) * time.Microsecond), Dur: time.Duration(to-from) * time.Microsecond}
	}
	l := []recording.Event{
		event("inner", 1, 10, 20), event("outer", 1, 0, 100), event("late", 1, 90, 120), event("within late", 1, 95, 99),
		event("other thread", 2, 50, 300), event("same begin", 1, 200, 210), event("same begin, longer", 1, 200, 230), event("after", 1, 230, 240),
		{Name: "moment", Ph: "I", Process: 2, Thread: 1, At: at.Add(95 * time.Microsecond)},
	}
	nest(l)
	var got []string
	for _, e := range l {
		got = append(got, e.Name+" "+e.Dur.String())
	}
	want := []string{"inner 10µs", "outer 90µs", "late 30µs", "within late 4µs", "other thread 250µs", "same begin 10µs", "same begin, longer 30µs", "after 10µs", "moment 0s"}
	if !slices.Equal(got, want) {
		t.Errorf("%q, not %q", got, want)
	}
}

// TestRecordedNests records a load with scripts, microtasks and a frame: on one thread
// nothing crosses, as Lighthouse needs it ("child cannot end after parent").
func TestRecordedNests(t *testing.T) {
	at := site(t, map[string]string{
		"/":      `<!doctype html><title>x</title><iframe src=/in></iframe><script src=/a.js></script><script>for (let i = 0; i < 20; i++) setTimeout(() => new Function("return " + i)(), i)</script>`,
		"/in":    `<p>in</p><script>Promise.resolve().then(() => { for (let i = 0; i < 1e4; i++); })</script>`,
		"/a.js":  `Promise.resolve().then(() => { const t = performance.now(); while (performance.now() < t + 3); });` + strings.Repeat("function f() { return [1, 2, 3].map((x) => x * 2) }\n", 2000),
		"/empty": "",
	})
	b := newOwn(t, at+"/empty")
	b.do("Page.enable", "{}")
	b.do("Tracing.start", `{"transferMode":"ReportEvents","categories":"-*,devtools.timeline,disabled-by-default-devtools.timeline,v8.execute"}`)
	b.do("Page.navigate", `{"url":"`+at+`/"}`)
	b.settle(300 * time.Millisecond)
	b.take()
	l := b.do("Tracing.end", "{}")
	b.settle(100 * time.Millisecond)
	type event struct {
		Name, Ph string
		TS, Dur  int64
		PID, TID int
	}
	var all []event
	seen := map[string]int{}
	for _, m := range append(l, b.take()...) {
		var v struct{ Params struct{ Value []event } }
		if err := json.Unmarshal([]byte(m), &v); err != nil {
			t.Fatal(err)
		}
		for _, e := range v.Params.Value {
			if seen[e.Name]++; e.Ph == "X" {
				all = append(all, e)
			}
		}
	}
	for _, name := range []string{"RunTask", "RunMicrotasks", "v8.compile", "EvaluateScript", "ParseHTML"} {
		if seen[name] == 0 {
			t.Errorf("no %s among %v", name, seen)
		}
	}
	for i, a := range all {
		for _, b := range all[i+1:] {
			if a.TS > b.TS {
				a, b = b, a
			}
			if a.PID == b.PID && a.TID == b.TID && a.TS < b.TS && b.TS < a.TS+a.Dur && a.TS+a.Dur < b.TS+b.Dur {
				t.Errorf("%+v crosses %+v", b, a)
			}
		}
	}
}
