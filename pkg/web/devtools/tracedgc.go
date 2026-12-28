package devtools

import (
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"sync/atomic"

	"godeep/board/clock"
	recording "github.com/darianmavgo/gomium/web/trace"
)

// collections records the garbage collections as V8's are, until the recorder isn't on
// any more. All of godeep has one heap, and one collection stops all of it, so the
// sizes are those of every tab with its tools. The time is that for which it stood
// still: the rest goes on beside the page.
type collections struct {
	r       *recording.Recorder
	process int
	ended   atomic.Bool
	seen    int64  // the number of the last one
	size    uint64 // of the heap at the last look
	made    uint64 // all that was ever allocated by then
}

func heapNow() (live, objects, made uint64) {
	s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}, {Name: "/memory/classes/heap/objects:bytes"}, {Name: "/gc/heap/allocs:bytes"}}
	metrics.Read(s)
	n := [3]uint64{}
	for i := range s {
		if s[i].Value.Kind() == metrics.KindUint64 {
			n[i] = s[i].Value.Uint64()
		}
	}
	return n[0], n[1], n[2]
}

func traceCollections(r *recording.Recorder, process int) *collections {
	c := &collections{r: r, process: process}
	var s debug.GCStats
	debug.ReadGCStats(&s)
	c.seen = s.NumGC
	_, c.size, c.made = heapNow()
	c.wait()
	return c
}

// wait has the next collection find something to clean up, and so tell of itself.
func (c *collections) wait() {
	type sentinel struct{ _ [16]*byte }
	runtime.AddCleanup(new(sentinel), func(c *collections) {
		if !c.ended.Load() {
			c.note()
			c.wait()
		}
	}, c)
}

func (c *collections) note() {
	var s debug.GCStats
	debug.ReadGCStats(&s)
	live, _, made := heapNow()
	if s.NumGC == c.seen || len(s.Pause) == 0 {
		return
	}
	before := max(c.size+made-c.made, live)
	c.seen, c.size, c.made = s.NumGC, live, made
	c.r.Add(recording.Event{Name: "MajorGC", Cat: recording.Timeline + ",v8", Ph: "X", At: clock.Now().Add(-clock.Since(s.PauseEnd[0]) - s.Pause[0]), Dur: s.Pause[0],
		Process: c.process, Thread: recording.Main, Args: recording.Args{"type": "allocation limit", "usedHeapSizeBefore": before, "usedHeapSizeAfter": live}})
}
