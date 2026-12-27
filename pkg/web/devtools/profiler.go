package devtools

import (
	"errors"
	"strconv"
	"time"

	"godeep/pkg/web/js"
	"godeep/pkg/web/v8"
)

// Profiler: which functions of a page's scripts run, for the Coverage panel
// (V8's v8-profiler-agent-impl.cc).

func init() { Register("Profiler", newProfiler) }

type profiler struct {
	s      *Session
	on     bool
	counts bool
	stop   func() // of precise coverage: new documents no longer begin with it
}

func newProfiler(s *Session) Part {
	p := &profiler{s: s}
	return Part{
		Commands: Commands{
			"enable":                func(*Call) (any, error) { p.on = true; return nil, nil },
			"disable":               p.disable,
			"startPreciseCoverage":  p.start,
			"stopPreciseCoverage":   p.end,
			"takePreciseCoverage":   p.take,
			"getBestEffortCoverage": p.best,
			"setSamplingInterval":   p.interval,
			"start":                 p.sample,
			"stop":                  p.sampled,
		},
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
		p.on = false
	}
	return nil, nil
}

// now is the time of V8's clock, in seconds.
func (p *profiler) now() float64 { return float64(time.Since(began).Microseconds())/1e6 + 1 }

var began = time.Now()

func (p *profiler) start(c *Call) (any, error) {
	var in struct {
		Counts bool `json:"callCount"`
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
	p.counts = in.Counts
	p.stop = p.s.target.Watch().Begin(func(rt any) { rt.(*js.Runtime).StartCoverage(in.Counts, true) })
	if rt := p.runtime(); rt != nil {
		rt.StartCoverage(in.Counts, false)
	}
	return map[string]any{"timestamp": p.now()}, nil
}

func (p *profiler) end(*Call) (any, error) {
	if !p.on {
		return nil, errProfilerOff
	}
	if p.stop != nil {
		p.stop()
		p.stop = nil
	}
	if rt := p.runtime(); rt != nil {
		rt.StopCoverage()
	}
	return nil, nil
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
			rt.StartCoverage(p.counts, false)
		}
	}
	return map[string]any{"result": p.told(l), "timestamp": p.now()}, nil
}

func (p *profiler) told(l []v8.ScriptCoverage) []scriptCoverage {
	out := []scriptCoverage{}
	for _, s := range l {
		t := scriptCoverage{Script: strconv.Itoa(s.Script.ID), URL: p.runtime().URLOf(s.Script)}
		for _, f := range s.Functions {
			t.Functions = append(t.Functions, functionCoverage{Name: f.Name, Ranges: []coverageRange{{f.Start, f.End, f.Count}}})
		}
		out = append(out, t)
	}
	return out
}

// best has nothing to tell: without precise coverage nothing is counted for it, as in
// Chromium for functions that have been collected.
func (p *profiler) best(*Call) (any, error) {
	if !p.on {
		return nil, errProfilerOff
	}
	return map[string]any{"result": []scriptCoverage{}}, nil
}

func (p *profiler) interval(*Call) (any, error) { return nil, nil }

func (p *profiler) sample(*Call) (any, error) {
	return nil, errors.New("Gomium can't sample functions yet")
}

func (p *profiler) sampled(*Call) (any, error) { return nil, errors.New("No recording profiles found") }
