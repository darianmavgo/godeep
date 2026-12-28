package devtools

import (
	"errors"
	"slices"
	"strconv"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/js"
	recording "github.com/darianmavgo/gomium/web/trace"
	"github.com/darianmavgo/gomium/web/v8"
)

// Profiler: which functions of a page's scripts run, for the Coverage panel
// (V8's v8-profiler-agent-impl.cc).

func init() { Register("Profiler", newProfiler) }

type profiler struct {
	s      *Session
	on     bool
	counts bool
	blocks bool
	stop   func() // of precise coverage: new documents no longer begin with it
	eager  bool   // it is told of without a question as a page loads
	deaf   func() // to how far the page's load is

	every    time.Duration  // between two samples
	last     int            // id of a profile
	mine     *v8.Profile    // the client's own
	profiles []namedProfile // console.profile's
}

func newProfiler(s *Session) Part {
	p := &profiler{s: s, every: time.Millisecond}
	return Part{
		Commands: Commands{
			"enable":                p.enable,
			"disable":               p.disable,
			"startPreciseCoverage":  p.start,
			"stopPreciseCoverage":   p.end,
			"takePreciseCoverage":   p.take,
			"getBestEffortCoverage": p.best,
			"setSamplingInterval":   p.interval,
			"start":                 p.sample,
			"stop":                  p.sampled,
		},
		Page:  func(shown *content.Page) { s.sample(shown); p.hear(); p.follow(shown) },
		Close: func() { _, _ = p.disable(nil) },
	}
}

var errProfilerOff = errors.New("Profiler is not enabled")

func (p *profiler) runtime() *js.Runtime {
	if p.s.page == nil {
		return nil
	}
	return p.s.page.Runtime
}

func (p *profiler) disable(*Call) (any, error) {
	if p.on {
		_, _ = p.end(nil)
		for _, o := range p.profiles {
			p.s.sampler.Stop(o.p)
		}
		if p.mine != nil {
			p.s.sampler.Stop(p.mine)
		}
		p.profiles, p.mine = nil, nil
		p.on = false
		p.hear()
	}
	return nil, nil
}

func (p *profiler) start(c *Call) (any, error) {
	var in struct {
		Counts bool `json:"callCount"`
		Blocks bool `json:"detailed"`
		Eager  bool `json:"allowTriggeredUpdates"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !p.on {
		return nil, errProfilerOff
	}
	if p.stop != nil {
		p.stop()
	}
	p.counts, p.blocks, p.eager = in.Counts, in.Blocks, in.Eager
	p.stop = p.s.target.Watch().Begin(func(rt any) { rt.(*js.Runtime).StartCoverage(in.Counts, in.Blocks, true) })
	if rt := p.runtime(); rt != nil {
		rt.StartCoverage(in.Counts, in.Blocks, false)
	}
	if p.deaf == nil && p.s.page != nil {
		_, p.deaf = p.s.page.WatchLife(p.step)
	}
	return map[string]any{"timestamp": recording.Seconds(time.Now())}, nil
}

func (p *profiler) end(*Call) (any, error) {
	if !p.on {
		return nil, errProfilerOff
	}
	if p.stop != nil {
		p.stop()
		p.stop = nil
	}
	p.follow(nil)
	if rt := p.runtime(); rt != nil {
		rt.StopCoverage()
	}
	return nil, nil
}

// follow has the coverage told of as page loads.
func (p *profiler) follow(page *content.Page) {
	if p.deaf != nil {
		p.deaf()
		p.deaf = nil
	}
	if p.stop == nil || page == nil {
		return
	}
	var steps []content.LifeStep
	steps, p.deaf = page.WatchLife(p.step)
	for _, s := range steps {
		p.step(s)
	}
}

// step tells of what ran since the last time, as the page has come to a step of its
// load. Chromium's first meaningful paint is the first contentful one, told of when the
// network has been quiet; here that is a second later.
func (p *profiler) step(s content.LifeStep) {
	switch s.Name {
	case "DOMContentLoaded":
		p.update("DomContentLoaded")
	case "firstPaint":
		p.update("firstPaint")
	case "firstContentfulPaint":
		p.update("firstMeaningfulPaintCandidate")
		p.update("firstContentfulPaint")
		if rt := p.runtime(); rt != nil {
			rt.After(time.Second, func() {
				if rt == p.runtime() {
					p.update("firstMeaningfulPaint")
				}
			})
		}
	}
}

func (p *profiler) update(occasion string) {
	if p.stop == nil || !p.eager {
		return
	}
	r, _ := p.take(nil)
	m := r.(map[string]any)
	m["occasion"] = occasion
	p.s.Event("Profiler.preciseCoverageDeltaUpdate", m)
}

type (
	coverageRange struct {
		Start int `json:"startOffset"`
		End   int `json:"endOffset"`
		Count int `json:"count"`
	}
	functionCoverage struct {
		Name   string          `json:"functionName"`
		Ranges []coverageRange `json:"ranges"`
		Blocks bool            `json:"isBlockCoverage"`
	}
	scriptCoverage struct {
		Script    string             `json:"scriptId"`
		URL       string             `json:"url"`
		Functions []functionCoverage `json:"functions"`
	}
)

func (p *profiler) take(*Call) (any, error) {
	if p.stop == nil {
		return nil, errors.New("Precise coverage has not been started.")
	}
	var l []v8.ScriptCoverage
	if rt := p.runtime(); rt != nil {
		var ok bool
		if l, ok = rt.Coverage(); !ok { // the page began before it knew
			rt.StartCoverage(p.counts, p.blocks, false)
		}
	}
	return map[string]any{"result": p.told(l), "timestamp": recording.Seconds(time.Now())}, nil
}

func (p *profiler) told(l []v8.ScriptCoverage) []scriptCoverage {
	out := []scriptCoverage{}
	for _, s := range l {
		t := scriptCoverage{Script: strconv.Itoa(s.Script.ID), URL: p.runtime().URLOf(s.Script)}
		for _, f := range s.Functions {
			g := functionCoverage{Name: f.Name, Ranges: []coverageRange{{f.Start, f.End, f.Count}}, Blocks: f.ByBlock}
			for _, b := range f.Blocks {
				g.Ranges = append(g.Ranges, coverageRange{b.From, b.To, b.Count})
			}
			t.Functions = append(t.Functions, g)
		}
		out = append(out, t)
	}
	return out
}

// best has only something to tell while precise coverage is on: nothing is counted for it.
func (p *profiler) best(*Call) (any, error) {
	var l []v8.ScriptCoverage
	if rt := p.runtime(); rt != nil {
		l = rt.BestCoverage()
	}
	return map[string]any{"result": p.told(l)}, nil
}

// CPU profiles: the functions that run, looked at once in a while.

type namedProfile struct {
	id, title string
	p         *v8.Profile
}

func (p *profiler) enable(*Call) (any, error) {
	p.on = true
	p.hear()
	return nil, nil
}

// hear has the page's scripts tell of console.profile.
func (p *profiler) hear() {
	if !p.on {
		if rt := p.runtime(); rt != nil {
			rt.OnProfile(nil)
		}
		return
	}
	rt := p.s.scripts()
	if rt == nil {
		return
	}
	rt.OnProfile(func(begin bool, title string, at []v8.Frame) {
		if !p.on || len(at) == 0 {
			return
		}
		place := map[string]any{"scriptId": strconv.Itoa(at[0].Script.ID), "lineNumber": at[0].Line + 1, "columnNumber": at[0].Column + 1}
		if begin {
			n := namedProfile{p.next(), title, p.s.sampling(p.every).Start()}
			p.profiles = append(p.profiles, n)
			p.s.Event("Profiler.consoleProfileStarted", map[string]any{"id": n.id, "location": place, "title": title})
			return
		}
		i := len(p.profiles) - 1
		if title != "" {
			i = slices.IndexFunc(p.profiles, func(o namedProfile) bool { return o.title == title })
		}
		if i < 0 {
			return
		}
		n := p.profiles[i]
		p.profiles = slices.Delete(p.profiles, i, i+1)
		p.s.sampler.Stop(n.p)
		p.s.Event("Profiler.consoleProfileFinished", map[string]any{"id": n.id, "location": place, "title": n.title, "profile": profileOf(n.p, rt)})
	})
}

func (p *profiler) next() string { p.last++; return strconv.Itoa(p.last) }

func (p *profiler) interval(c *Call) (any, error) {
	var in struct{ Interval int }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	switch {
	case p.mine != nil || len(p.profiles) > 0:
		return nil, errors.New("Cannot change sampling interval when profiling.")
	case in.Interval <= 0:
		return nil, errors.New("Invalid sampling interval")
	}
	p.every = time.Duration(in.Interval) * time.Microsecond
	return nil, nil
}

func (p *profiler) sample(*Call) (any, error) {
	switch {
	case p.mine != nil:
		return nil, nil
	case !p.on:
		return nil, errProfilerOff
	}
	p.next()
	p.mine = p.s.sampling(p.every).Start()
	return nil, nil
}

func (p *profiler) sampled(*Call) (any, error) {
	if p.mine == nil {
		return nil, errors.New("No recording profiles found")
	}
	l := p.mine
	p.mine = nil
	p.s.sampler.Stop(l)
	return map[string]any{"profile": profileOf(l, p.runtime())}, nil
}

// sampling is what looks at the page's scripts, for profiles and for recordings of the
// Performance panel. every is how often if nobody else has it look already.
func (s *Session) sampling(every time.Duration) *js.Sampler {
	if s.sampler == nil {
		s.sampler = js.NewSampler()
		s.sample(s.page)
	}
	s.sampler.Every(every)
	return s.sampler
}

// sample goes over to the scripts of p.
func (s *Session) sample(p *content.Page) {
	if s.sampler != nil {
		if p == nil {
			s.sampler.On(nil)
		} else {
			s.sampler.On(p.Runtime)
		}
	}
}

type profileNode struct {
	ID       int            `json:"id"`
	Call     callFrame      `json:"callFrame"`
	Hits     int            `json:"hitCount"`
	Children []int          `json:"children,omitempty"`
	Ticks    []positionTick `json:"positionTicks,omitempty"`
}

type positionTick struct {
	Line  int `json:"line"`
	Ticks int `json:"ticks"`
}

func frameOf(n *v8.ProfileNode, rt *js.Runtime) callFrame {
	f := callFrame{n.Function, "0", "", n.Line, n.Column}
	if n.Script != nil {
		if f.Script = strconv.Itoa(n.Script.ID); rt != nil {
			f.URL = rt.URLOf(n.Script)
		}
	}
	return f
}

// profileOf is p, which has ended, as the protocol has it.
func profileOf(p *v8.Profile, rt *js.Runtime) any {
	tree, seen := p.Tree()
	nodes := make([]profileNode, len(tree))
	for i := range tree {
		n := &tree[i]
		nodes[i] = profileNode{ID: i + 1, Call: frameOf(n, rt), Hits: n.Hits, Children: n.Children}
		for _, l := range n.Lines {
			nodes[i].Ticks = append(nodes[i].Ticks, positionTick{l[0], l[1]})
		}
	}
	samples, deltas := sampleTimes(seen)
	from, last := recording.Micros(p.Begun()), int64(0)
	for _, d := range deltas {
		last += d
	}
	return map[string]any{"nodes": nodes, "startTime": from, "endTime": max(recording.Micros(time.Now()), from+last), "samples": samples, "timeDeltas": deltas}
}

func sampleTimes(l []v8.ProfileSample) (nodes []int, deltas []int64) {
	nodes, deltas = []int{}, []int64{}
	last := int64(0)
	for _, s := range l {
		at := s.At.Microseconds()
		nodes, deltas = append(nodes, s.Node), append(deltas, at-last)
		last = at
	}
	return nodes, deltas
}
