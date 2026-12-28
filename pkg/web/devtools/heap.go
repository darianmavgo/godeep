package devtools

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// HeapProfiler is what the Memory panel asks: pictures of what the page's scripts hold
// (v8/src/inspector/v8-heap-profiler-agent-impl.cc, pkg/web/v8/value/heap.go).

func init() {
	Register("HeapProfiler", newHeapProfiler)
	Register("Memory", newMemory)
}

type heapProfiler struct {
	s    *Session
	ids  *value.HeapIDs // they go on from page to page
	line *heapLine      // allocations on the timeline, while they are recorded
	on   bool
	made *v8.Allocations // while they are sampled
}

type heapLine struct {
	begun  time.Time
	at     []uint64 // microseconds
	last   []uint32 // the highest id then
	counts []uint64
	bytes  []uint64
}

func newHeapProfiler(s *Session) Part {
	h := &heapProfiler{s: s}
	return Part{
		Commands: Commands{
			"enable":                   func(*Call) (any, error) { h.on = true; return nil, nil },
			"disable":                  func(*Call) (any, error) { h.line, h.ids, h.on = nil, nil, false; h.unsample(); return nil, nil },
			"collectGarbage":           func(*Call) (any, error) { runtime.GC(); return nil, nil },
			"takeHeapSnapshot":         h.take,
			"startTrackingHeapObjects": h.track,
			"stopTrackingHeapObjects":  h.untrack,
			"addInspectedHeapObject":   h.inspect,
			"getObjectByHeapObjectId":  h.object,
			"getHeapObjectId":          h.id,
			"startSampling":            h.sample,
			"getSamplingProfile":       h.sampled,
			"stopSampling": func(c *Call) (any, error) {
				p, err := h.sampled(c)
				h.unsample()
				return p, err
			},
		},
		Page: func(p *content.Page) {
			if h.made != nil && p != nil {
				js.Sampled(h.made, p.Runtime)
			}
			if h.on {
				s.Event("HeapProfiler.resetProfiles", struct{}{})
			}
		},
		Close: func() { h.line, h.ids = nil, nil; h.unsample() },
	}
}

type heapOptions struct {
	Progress bool `json:"reportProgress"`
	Numbers  bool `json:"captureNumericValue"`
}

func (h *heapProfiler) take(c *Call) (any, error) {
	var in heapOptions
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	return nil, h.send(in)
}

// picture is one of the page as it is now.
func (h *heapProfiler) picture(numbers bool, progress func(done, total int)) (*value.Heap, error) {
	rt := h.s.scripts()
	if rt == nil {
		return nil, &Error{Code: serverError, Message: "Failed to take heap snapshot"}
	}
	var heap *value.Heap
	heap, h.ids = rt.TakeHeap(h.ids, numbers, progress)
	return heap, nil
}

func (h *heapProfiler) send(in heapOptions) error {
	var progress func(done, total int)
	if in.Progress {
		progress = func(done, total int) {
			h.s.Event("HeapProfiler.reportHeapSnapshotProgress", map[string]any{"done": done, "total": total})
		}
	}
	heap, err := h.picture(in.Numbers, progress)
	if err != nil {
		return err
	}
	if in.Progress {
		n, _ := heap.Size()
		h.s.Event("HeapProfiler.reportHeapSnapshotProgress", map[string]any{"done": n, "total": n, "finished": true})
	}
	if l := h.line; l != nil {
		for i := range l.at {
			heap.Samples = append(heap.Samples, [2]uint64{l.at[i], uint64(l.last[i])})
		}
	}
	return heap.Write(heapChunks{h.s})
}

// object is the value that a snapshot has under an id, for the console and the pop-up of
// a row in the Memory panel.
func (h *heapProfiler) object(c *Call) (any, error) {
	var in struct{ ObjectID, ObjectGroup string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	_, v, err := h.find(in.ObjectID)
	if err != nil {
		return nil, err
	}
	w, err := h.s.run.world()
	if err != nil {
		return nil, err
	}
	o, err := w.remote(v, in.ObjectGroup, idOnly)
	if err != nil {
		return nil, err
	}
	return map[string]any{"result": o}, nil
}

func (h *heapProfiler) id(c *Call) (any, error) {
	var in struct{ ObjectID string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	_, o, err := h.s.run.object(in.ObjectID)
	if err != nil {
		return nil, err
	}
	if h.ids == nil {
		h.ids = value.NewHeapIDs()
	}
	return map[string]any{"heapSnapshotObjectId": strconv.FormatUint(uint64(h.ids.ID(o.v)), 10)}, nil
}

// heapChunks sends what is written to it.
type heapChunks struct{ s *Session }

func (w heapChunks) Write(b []byte) (int, error) {
	w.s.Event("HeapProfiler.addHeapSnapshotChunk", map[string]any{"chunk": string(b)})
	return len(b), nil
}

const leastHeapWait = 50 * time.Millisecond // as in V8

func (h *heapProfiler) track(*Call) (any, error) {
	if h.line != nil {
		return nil, nil
	}
	l := &heapLine{begun: time.Now()}
	h.line = l
	_, _ = h.picture(false, nil) // what there is has its ids before what is new
	h.later(l, leastHeapWait)
	return nil, nil
}

// update tells of what is new and what has gone, and comes again. All of the heap is
// looked at for that, so it takes at most a tenth of the time.
func (h *heapProfiler) update(l *heapLine) {
	if h.line != l {
		return
	}
	start := time.Now()
	if heap, err := h.picture(false, nil); err == nil { // else there is no page just now
		h.tell(l, heap)
	}
	h.later(l, max(leastHeapWait, 9*time.Since(start)))
}

func (h *heapProfiler) later(l *heapLine, wait time.Duration) {
	time.AfterFunc(wait, func() {
		h.s.target.Do(func(*content.Page) { h.s.guard("HeapProfiler", func() { h.update(l) }) })
	})
}

func (h *heapProfiler) tell(l *heapLine, heap *value.Heap) {
	l.at, l.last = append(l.at, uint64(time.Since(l.begun).Microseconds())), append(l.last, h.ids.Last())
	l.counts, l.bytes = append(l.counts, 0), append(l.bytes, 0)
	counts, bytes := heap.Since(l.last)
	news := []uint64{}
	for i := range counts {
		if counts[i] != l.counts[i] || bytes[i] != l.bytes[i] {
			news = append(news, uint64(i), counts[i], bytes[i])
		}
	}
	l.counts, l.bytes = counts, bytes
	if len(news) > 0 {
		h.s.Event("HeapProfiler.heapStatsUpdate", map[string]any{"statsUpdate": news})
	}
	h.s.Event("HeapProfiler.lastSeenObjectId", map[string]any{"lastSeenObjectId": h.ids.Last(), "timestamp": float64(time.Now().UnixMicro()) / 1000})
}

func (h *heapProfiler) untrack(c *Call) (any, error) {
	var in heapOptions
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if l := h.line; l != nil {
		if heap, err := h.picture(false, nil); err == nil {
			h.tell(l, heap)
		}
	}
	err := h.send(in)
	h.line = nil
	return nil, err
}

func newMemory(s *Session) Part {
	return Part{Commands: Commands{
		"getDOMCounters": func(*Call) (any, error) {
			documents, nodes, listeners := 0, 0, 0
			if s.page != nil {
				documents, nodes = s.page.Counters()
				if s.page.Runtime != nil {
					listeners = s.page.Runtime.Listeners()
				}
			}
			return map[string]any{"documents": documents, "nodes": nodes, "jsEventListeners": listeners}, nil
		},
		"forciblyPurgeJavaScriptMemory":      func(*Call) (any, error) { runtime.GC(); return nil, nil },
		"setPressureNotificationsSuppressed": func(*Call) (any, error) { return nil, nil },
	}}
}

// find is the object with the id of a snapshot.
func (h *heapProfiler) find(text string) (id uint32, v value.Value, err error) {
	n, err := strconv.ParseInt(text, 10, 32)
	if err != nil {
		return 0, v, errors.New("Invalid heap snapshot object id")
	}
	v, ok := h.ids.Find(uint32(n))
	if !ok {
		return 0, v, errors.New("Object is not available")
	}
	return uint32(n), v, nil
}

// inspect makes the object what $0 is in the console. That does not keep it alive.
func (h *heapProfiler) inspect(c *Call) (any, error) {
	var in struct{ HeapObjectID string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	id, _, err := h.find(in.HeapObjectID)
	if err != nil {
		return nil, err
	}
	h.s.inspect(func(context.Context, *world) value.Value {
		if v, ok := h.ids.Find(id); ok {
			return v
		}
		return value.Undefined()
	})
	return nil, nil
}
