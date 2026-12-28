package devtools

import (
	"errors"
	"fmt"

	"godeep/pkg/web/content"
)

// Log: what the browser itself says of a page in the console
// (blink's inspector_log_agent.cc).

func init() { Register("Log", newLog) }

type notes struct {
	s    *Session
	on   bool
	stop func()
	over map[string]float64     // see content.Page.WarnOf
	in   map[*content.Page]bool // that warn
	end  func()
}

func newLog(s *Session) Part {
	n := &notes{s: s}
	return Part{
		Commands: Commands{
			"enable":  n.enable,
			"disable": func(*Call) (any, error) { n.on = false; n.leave(); n.warn(nil); return nil, nil },
			"clear": func(*Call) (any, error) {
				if s.page != nil {
					s.page.ForgetNotes()
				}
				return nil, nil
			},
			"startViolationsReport": n.violations,
			"stopViolationsReport": func(*Call) (any, error) {
				if s.worker() != nil {
					return nil, errNoViolations
				}
				n.warn(nil)
				return nil, nil
			},
		},
		Page: func(*content.Page) {
			n.leave()
			if n.on {
				n.begin()
			}
			n.warn(n.over)
		},
		Close: func() { n.leave(); n.warn(nil) },
	}
}

func (n *notes) enable(*Call) (any, error) {
	if !n.on {
		n.on = true
		n.begin()
	}
	return nil, nil
}

var errNoViolations = errors.New("Violations are not supported for this target")

// violations has the client warned of what is bad for a page's speed. Of the kinds of
// Chromium there are no longLayout and no blockedParser yet; of longTask it tells nobody here.
func (n *notes) violations(c *Call) (any, error) {
	var in struct {
		Config []struct {
			Name      string
			Threshold float64
		}
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !n.on {
		return nil, errors.New("Log is not enabled")
	}
	if n.s.worker() != nil {
		return nil, errNoViolations
	}
	over := map[string]float64{}
	for _, k := range in.Config {
		over[k.Name] = k.Threshold
	}
	n.warn(over)
	return nil, nil
}

// warn has the page and the frames in it warn of what is over that, or of nothing.
func (n *notes) warn(over map[string]float64) {
	if n.end != nil {
		n.end()
		n.end = nil
	}
	for p := range n.in {
		p.WarnOf(n, nil, nil)
	}
	n.over, n.in = over, map[*content.Page]bool{}
	top := n.s.page
	if len(over) == 0 || top == nil {
		return
	}
	watch := func(p *content.Page, came bool) {
		if !came {
			delete(n.in, p)
			return
		}
		n.in[p] = true
		p.WarnOf(n, over, func(e content.ConsoleEntry) { n.tell(p, e) })
	}
	watch(top, true)
	n.end = top.WatchEngines(watch)
}

func (n *notes) leave() {
	if n.stop != nil {
		n.stop()
		n.stop = nil
	}
}

type logEntry struct {
	Source   string  `json:"source"`
	Level    string  `json:"level"`
	Text     string  `json:"text"`
	Time     float64 `json:"timestamp"`
	URL      string  `json:"url,omitempty"`
	Category string  `json:"category,omitempty"`
	Line     *int    `json:"lineNumber,omitempty"` // counts from 0
	Stack    any     `json:"stackTrace,omitempty"`
	// Request is the request that it is about, in the Network domain.
	Request string `json:"networkRequestId,omitempty"`
}

var logLevels = map[string]string{"error": "error", "warn": "warning", "warning": "warning", "debug": "verbose"}

func (n *notes) begin() {
	p := n.s.page
	if p == nil {
		return
	}
	tell := func(e content.ConsoleEntry) { n.tell(p, e) }
	before, gone, stop := p.WatchNotes(tell)
	n.stop = stop
	if gone > 0 {
		tell(content.ConsoleEntry{Source: content.FromOther, Level: "warn", Text: fmt.Sprintf("%d log entries are not shown.", gone)})
	}
	for _, e := range before {
		tell(e)
	}
}

// tell gives the client what the browser says of p.
func (n *notes) tell(p *content.Page, e content.ConsoleEntry) {
	level := logLevels[e.Level]
	if level == "" {
		level = "info"
	}
	entry := logEntry{Source: e.Source, Level: level, Text: e.Text, Time: float64(e.Time), URL: e.URL, Category: e.Category, Request: e.Request}
	if e.Line > 0 {
		at := e.Line - 1
		entry.Line = &at
	}
	if t := trace(p.Runtime, e.Here, e.Led); t != nil {
		entry.Stack = t
		if len(t.Frames) > 0 {
			at := t.Frames[0].Line
			entry.URL, entry.Line = t.Frames[0].URL, &at
		}
	}
	if len(e.Frames) > 0 {
		entry.Stack = stackTrace(e.Frames)
	}
	n.s.Event("Log.entryAdded", map[string]any{"entry": entry})
}
