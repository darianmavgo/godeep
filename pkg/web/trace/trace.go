// Package trace is what a recording of the Performance panel consists of: events in
// the form of Chromium's tracing, which the page's parts give as they work. Without a
// recording each of them only looks whether there is one.
package trace

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/board/clock"
	"godeep/pkg/web/dom"
)

var began = clock.Now()

// Seconds is t as the developer tools' protocol has it, and Micros as events do.
func Seconds(t time.Time) float64 { return t.Sub(began).Seconds() + 1 }

// Micros is Seconds in millionths.
func Micros(t time.Time) int64 { return t.Sub(began).Microseconds() + 1e6 }

// Args are what an event says.
type Args = map[string]any

// Event is one, with the phase Ph: X with a duration, I and R for a moment, b, n and e
// for the begin, middle and end of what has an ID, P for a part of a profile.
type Event struct {
	Name, Cat, Ph string
	At            time.Time
	Dur           time.Duration
	ID            string
	Args          Args
	Process       int
	Thread        int
}

// The threads there are in each process, as Chromium has them.
const (
	Main = iota + 1
	Compositor
	Rasterizer // the first of those that Aside gives
)

// Rasterizers is how many of them there are at most.
const Rasterizers = 8

// Browser is the process of what isn't a page's.
const Browser = 1

// MaxEvents is where a recording is full.
const MaxEvents = 2_000_000

// Shots is how many screenshots there may be, and how long their longer side.
type Shots struct{ Size, Most int }

// Recorder takes the events of one recording, from any goroutine.
type Recorder struct {
	Frame string // the main frame's id
	Shots Shots

	only, without []string
	mu            sync.Mutex
	events        []Event
	full          bool
}

// NewRecorder records what is in categories, a list such as that of trace_event's
// configuration: "-*,v8,disabled-by-default-devtools.timeline".
func NewRecorder(frame, categories string) *Recorder {
	r := &Recorder{Frame: frame}
	for _, c := range strings.Split(categories, ",") {
		if c = strings.TrimSpace(c); strings.HasPrefix(c, "-") {
			r.without = append(r.without, c[1:])
		} else if c != "" {
			r.only = append(r.only, c)
		}
	}
	return r
}

const byDefault = "disabled-by-default-"

// Wants reports whether events of a category are recorded. cat may be several, such as
// "blink,devtools.timeline": one is enough.
func (r *Recorder) Wants(cat string) bool {
	if r == nil {
		return false
	}
	for cat != "" {
		var c string
		c, cat, _ = strings.Cut(cat, ",")
		if is(r.only, c) {
			return true
		}
		if len(r.only) == 0 && !strings.HasPrefix(c, byDefault) && !is(r.without, c) {
			return true
		}
	}
	return false
}

func is(list []string, c string) bool {
	for _, l := range list {
		if head, some := strings.CutSuffix(l, "*"); l == c || some && strings.HasPrefix(c, head) && (head != "" || !strings.HasPrefix(c, byDefault)) {
			return true
		}
	}
	return false
}

// Add records e if its category is asked for.
func (r *Recorder) Add(e Event) {
	if !r.Wants(e.Cat) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.events) >= MaxEvents {
		r.full = true
		return
	}
	r.events = append(r.events, e)
}

// Len is how many events there are, and Full whether some had no room.
func (r *Recorder) Len() (n int, full bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events), r.full
}

// Take returns the events and forgets them.
func (r *Recorder) Take() []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.events
	r.events = nil
	return l
}

// Slot is where a tab has its recorder while there is a recording.
type Slot struct {
	Nodes    dom.Numbers // of all pages of the tab
	r        atomic.Pointer[Recorder]
	measured atomic.Bool
	meter    Meter
	Audio    Audio
	asides   atomic.Uint32 // which rasterizers are at work
	last     atomic.Int64  // the process of the last page, less than 0 if that is empty
	threads  atomic.Int32  // how many workers there were
	running  threads
}

// Set begins a recording, or ends it with nil.
func (s *Slot) Set(r *Recorder) { s.r.Store(r) }

// On is the recorder, or nil.
func (s *Slot) On() *Recorder {
	if s == nil {
		return nil
	}
	return s.r.Load()
}

type slotKey struct{}

// With has the pages that are loaded with ctx recorded by s.
func With(ctx context.Context, s *Slot) context.Context { return context.WithValue(ctx, slotKey{}, s) }

var processes, samples atomic.Int64

// Sample is a new number for what a script did, by which a profile may tell where it was.
func Sample() int64 { return samples.Add(1) }

// Page is what a page, and its scripts, record with. One goroutine at a time has it.
// Nil records nothing.
type Page struct {
	Process    int
	Thread     int    // Main, or that of a worker
	Navigation string // the request of its document
	slot       *Slot
	in         *Page  // that a worker is of
	frame      string // after the main one's; "" for that
	id         string // of its frame in the protocol; "": not known
	tasks      *tasks
	working    *working

	// Count, if set, is asked now and then for what UpdateCounters has.
	Count   func() Args
	counted time.Time // when it may be asked again
}

// NewPage is for a page that is loaded with ctx, which is nil without a Slot. around is
// that of the page whose frame it is in, or nil; id is what the protocol calls that frame, if
// it is known, and frame a number of it. An empty page (about:blank) has the
// process of the one before it, and the next page that of an empty one: the tools go to
// one before they record a load, and it is not to be a process beside that of the page.
func NewPage(ctx context.Context, around *Page, frame, id string, empty bool) *Page {
	s, _ := ctx.Value(slotKey{}).(*Slot)
	if s == nil {
		return nil
	}
	if around != nil {
		return &Page{Process: around.Process, Thread: around.Thread, slot: s, frame: around.frame + "." + frame, id: id, tasks: around.tasks, working: around.working}
	}
	n := s.last.Load()
	if n == 0 || n > 0 && !empty {
		n = processes.Add(1) + Browser
	}
	n = max(n, -n)
	if s.last.Store(n); empty {
		s.last.Store(-n)
	}
	return &Page{Process: int(n), Thread: Main, slot: s, tasks: new(tasks), working: new(working)}
}

// On is the recorder of the recording that is on now, or nil.
func (p *Page) On() *Recorder {
	if p == nil {
		return nil
	}
	return p.slot.On()
}

// Frame is the id of the page's frame.
func (p *Page) Frame(r *Recorder) string {
	if p.id != "" {
		return p.id
	}
	return r.Frame + p.frame
}

// Node is the number of n for the tools, 0 if n is nil.
func (p *Page) Node(n *dom.Node) int {
	if p == nil {
		return 0
	}
	return p.slot.Nodes.Of(n)
}

// Outermost reports whether the page is in no other's frame.
func (p *Page) Outermost() bool { return p.frame == "" }

// Categories of most events.
const (
	Timeline   = "devtools.timeline"
	Details    = byDefault + "devtools.timeline"
	Frames     = byDefault + "devtools.timeline.frame"
	Screenshot = byDefault + "devtools.screenshot"
	UserTiming = "blink.user_timing"
	Console    = "blink.console"
	Stacks     = byDefault + "devtools.timeline.stack"
	Profiler   = byDefault + "v8.cpu_profiler"
	Scripts    = byDefault + "devtools.v8-source-rundown"
	Sources    = byDefault + "devtools.v8-source-rundown-sources"
	Targets    = byDefault + "devtools.target-rundown"
)

// Since records what has gone on from start until now.
func (p *Page) Since(r *Recorder, name, cat string, start time.Time, args Args) {
	r.Add(Event{Name: name, Cat: cat, Ph: "X", At: start, Dur: clock.Since(start), Args: args, Process: p.Process, Thread: p.Thread})
}

// Now records a moment.
func (p *Page) Now(r *Recorder, name, cat string, args Args) {
	r.Add(Event{Name: name, Cat: cat, Ph: "I", At: clock.Now(), Args: args, Process: p.Process, Thread: p.Thread})
}

// Mark records a point of the page's life, such as firstPaint.
func (p *Page) Mark(r *Recorder, name, cat string, at time.Time, args Args) {
	if args == nil {
		args = Args{}
	}
	args["frame"] = p.Frame(r)
	r.Add(Event{Name: name, Cat: cat, Ph: "R", At: at, Args: args, Process: p.Process, Thread: p.Thread})
}

// Data are Args for an event with the frame among its data. A worker is in none.
func (p *Page) Data(r *Recorder, more Args) Args {
	if more == nil {
		more = Args{}
	}
	if p.in == nil {
		more["frame"] = p.Frame(r)
	}
	return Args{"data": more}
}

// idle is how long a look for something to do may take that isn't recorded.
const idle = 100 * time.Microsecond

// Aside is a thread for work that isn't done on the main one, one that has nothing else to
// do until done is called: what overlaps can't be on the same. If all have, it is the last.
func (p *Page) Aside() (thread int, done func()) {
	for i := 0; i < Rasterizers-1; {
		was := p.slot.asides.Load()
		if was&(1<<i) != 0 {
			i++
		} else if p.slot.asides.CompareAndSwap(was, was|1<<i) {
			return Rasterizer + i, func() { p.slot.asides.And(^uint32(1 << i)) }
		}
	}
	return Rasterizer + Rasterizers - 1, nothing
}

// tasks is how deep a page and its frames are in tasks. A frame that loads has a goroutine
// of its own, so that its tasks and the page's may overlap: together they are one then.
type tasks struct {
	mu    sync.Mutex
	open  int
	start time.Time // of the first
	was   int       // events by then
}

// Task is the begin of a task; the function that it returns ends it. A task in another
// is a part of that.
func (p *Page) Task() (end func()) {
	r := p.On()
	if r == nil {
		if !p.Measured() {
			return nothing
		}
		end := p.Work(Other)
		return func() { end(false) }
	}
	work := p.Work(Other)
	t := p.tasks
	t.mu.Lock()
	if t.open++; t.open == 1 {
		t.start = clock.Now()
		t.was, _ = r.Len()
	}
	t.mu.Unlock()
	return func() {
		work(false)
		t.mu.Lock()
		t.open--
		last, start, was := t.open == 0, t.start, t.was
		t.mu.Unlock()
		if last {
			if n, _ := r.Len(); n == was && clock.Since(start) < idle {
				return
			}
			p.Since(r, "RunTask", Details, start, Args{})
			p.count(r)
		}
	}
}

func nothing() {}

// count records the counters, which may take a 20th of the time.
func (p *Page) count(r *Recorder) {
	start := clock.Now()
	if p.Count == nil || start.Before(p.counted) || !r.Wants(Details) {
		return
	}
	p.Now(r, "UpdateCounters", Details, Args{"data": p.Count()})
	p.counted = clock.Now().Add(max(100*time.Millisecond, 20*clock.Since(start)))
}
