package devtools

import (
	"strconv"
	"time"

	"godeep/pkg/web/content"
)

// Profiler: which functions of the page's scripts have run
// (V8's v8-profiler-agent-impl.cc). Blocks inside functions aren't told apart.

func init() { Join("Profiler", newProfiler) }

type profiler struct {
	s      *Session
	on     bool
	counts bool
	stop   func() // for the pages to come; nil: nothing is counted
}

var errProfilerOff = &Error{Code: serverError, Message: "Profiler is not enabled"}

func newProfiler(s *Session) Part {
	p := &profiler{s: s}
	return Part{
		Commands: Commands{
			"enable":               func(*Call) (any, error) { p.on = true; return nil, nil },
			"disable":              func(*Call) (any, error) { p.end(); p.on = false; return nil, nil },
			"startPreciseCoverage": p.start,
			"takePreciseCoverage":  p.take,
			"stopPreciseCoverage": func(*Call) (any, error) {
				if !p.on {
					return nil, errProfilerOff
				}
				p.end()
				return nil, nil
			},
		},
		Close: p.end,
	}
}

func (p *profiler) cover(page *content.Page, on bool) {
	if page != nil && page.Runtime != nil && page.Runtime.Covering() != on {
		page.Runtime.Cover(on)
	}
}

func (p *profiler) end() {
	if p.stop != nil {
		p.stop()
		p.stop = nil
		p.cover(p.s.page, false)
	}
}

func (p *profiler) start(c *Call) (any, error) {
	var in struct {
		CallCount bool `json:"callCount"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !p.on {
		return nil, errProfilerOff
	}
	p.counts = in.CallCount
	if p.stop == nil {
		p.stop = p.s.target.Watch().Cover()
	}
	p.cover(p.s.page, true)
	return map[string]any{"timestamp": Timestamp(time.Now())}, nil
}

func (p *profiler) take(*Call) (any, error) {
	if p.stop == nil {
		return nil, &Error{Code: serverError, Message: "Precise coverage has not been started."}
	}
	scripts := []any{}
	if p.s.page != nil && p.s.page.Runtime != nil {
		for _, s := range p.s.page.Runtime.TakeCovered(p.counts) {
			functions := make([]any, len(s.Functions))
			for i, f := range s.Functions {
				functions[i] = map[string]any{"functionName": f.Name, "isBlockCoverage": false,
					"ranges": []any{map[string]any{"startOffset": f.Start, "endOffset": f.End, "count": f.Count}}}
			}
			scripts = append(scripts, map[string]any{"scriptId": strconv.Itoa(s.Script.ID), "url": s.Script.Name, "functions": functions})
		}
	}
	return map[string]any{"result": scripts, "timestamp": Timestamp(time.Now())}, nil
}
