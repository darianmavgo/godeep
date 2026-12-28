package devtools

import (
	"errors"
	"runtime/metrics"
	"time"

	"godeep/pkg/web/content"
	recording "github.com/darianmavgo/gomium/web/trace"
)

func init() { Register("Performance", newPerformance) }

// performance is the domain that the Performance monitor asks for its numbers
// (blink's InspectorPerformanceAgent). Those that Chromium has and nothing counts here,
// such as MediaKeys, are left out.
type performance struct {
	s     *Session
	meter *recording.Meter // nil: off
	stop  func()

	census content.Census
	of     *content.Page
	again  time.Time // when the page may be counted again
}

func newPerformance(s *Session) Part {
	p := &performance{s: s}
	return Part{
		Commands: Commands{"enable": p.enable, "disable": p.disable, "setTimeDomain": p.setDomain, "getMetrics": p.metrics},
		Page:     func(*content.Page) { p.hear() },
		Close:    func() { _, _ = p.disable(nil) },
	}
}

const timeTicks = "timeTicks"

// domain checks a time domain: a goroutine has no processor time of its own.
func domain(name string) error {
	switch name {
	case "", timeTicks:
		return nil
	case "threadTicks":
		return errors.New("Thread time is not supported on this platform.")
	}
	return errors.New("Invalid time domain specification.")
}

func (p *performance) enable(c *Call) (any, error) {
	var in struct{ TimeDomain string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if p.meter != nil {
		if in.TimeDomain != "" && in.TimeDomain != timeTicks {
			return nil, errors.New("Cannot change time domain while performance metrics collection is enabled.")
		}
		return nil, nil
	}
	if err := domain(in.TimeDomain); err != nil {
		return nil, err
	}
	p.meter, p.stop = p.s.target.Watch().Trace.Measure()
	p.hear()
	return nil, nil
}

// hear has console.timeStamp send the numbers, while they are on.
func (p *performance) hear() {
	if p.meter == nil {
		if p.s.page != nil && p.s.page.Runtime != nil {
			p.s.page.Runtime.OnStamp(nil)
		}
		return
	}
	rt := p.s.scripts()
	if rt == nil {
		return
	}
	rt.OnStamp(func(title string) {
		if l, err := p.metrics(nil); err == nil && p.meter != nil {
			p.s.Event("Performance.metrics", map[string]any{"metrics": l.(map[string]any)["metrics"], "title": title})
		}
	})
}

func (p *performance) disable(*Call) (any, error) {
	if p.meter != nil {
		p.stop()
		p.meter, p.stop, p.of = nil, nil, nil
		p.hear()
	}
	return nil, nil
}

func (p *performance) setDomain(c *Call) (any, error) {
	var in struct{ TimeDomain string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if p.meter != nil {
		return nil, errors.New("Cannot set time domain while performance metrics collection is enabled.")
	}
	return nil, domain(in.TimeDomain)
}

type metric struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

func (p *performance) metrics(*Call) (any, error) {
	l := []metric{}
	if p.meter == nil {
		return map[string]any{"metrics": l}, nil
	}
	add := func(name string, v float64) { l = append(l, metric{name, v}) }
	add("Timestamp", recording.Seconds(time.Now()))
	page := p.s.page
	if page != nil {
		if start := time.Now(); page != p.of || start.After(p.again) {
			p.census, p.of = page.Census(), page
			p.again = start.Add(20 * time.Since(start))
		}
		add("Documents", float64(p.census.Documents))
		add("Frames", float64(p.census.Documents))
		add("JSEventListeners", float64(p.census.Listeners))
		add("LayoutObjects", float64(p.census.Boxes))
		add("Nodes", float64(p.census.Nodes))
	}
	var at *recording.Page
	if page != nil {
		at = page.Meter()
	}
	t := p.meter.Totals(at)
	add("LayoutCount", float64(t.Layouts))
	add("RecalcStyleCount", float64(t.Styles))
	for _, w := range []struct {
		name string
		of   recording.Work
	}{{"LayoutDuration", recording.Layout}, {"RecalcStyleDuration", recording.Style}, {"DevToolsCommandDuration", recording.Command}, {"ScriptDuration", recording.Script}} {
		add(w.name, t.Took[w.of].Seconds())
	}
	add("V8CompileDuration", t.Compiling.Seconds())
	add("TaskDuration", t.Task().Seconds())
	add("TaskOtherDuration", t.Took[recording.Other].Seconds())
	add("ProcessTime", processTime())
	if page != nil {
		add("JSHeapUsedSize", float64(p.census.Heap))
		add("JSHeapTotalSize", float64(p.census.Heap))
		add("FirstMeaningfulPaint", 0) // Chromium's is always that
		navigation, complete := page.Moments()
		seconds := func(t time.Time) float64 {
			if t.IsZero() {
				return 0
			}
			return recording.Seconds(t)
		}
		add("DomContentLoaded", seconds(complete))
		add("NavigationStart", seconds(navigation))
	}
	return map[string]any{"metrics": l}, nil
}

// processTime is about how long the processors have worked for godeep, as of the last
// garbage collection.
func processTime() float64 {
	s := []metrics.Sample{{Name: "/cpu/classes/total:cpu-seconds"}, {Name: "/cpu/classes/idle:cpu-seconds"}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindFloat64 || s[1].Value.Kind() != metrics.KindFloat64 {
		return 0
	}
	return max(s[0].Value.Float64()-s[1].Value.Float64(), 0)
}
