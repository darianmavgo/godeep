package js

import "godeep/pkg/web/v8"

// StackFrames are the functions of the page that run now, at most limit, and then those
// that led there. It's for what a script calls: on the goroutine of the page.
func (r *Runtime) StackFrames(limit int) []v8.StackFrame {
	if r == nil || r.v8iso == nil {
		return nil
	}
	l, i := r.v8iso.StackFrames(limit), 0
	first := r.v8iso.Outermost()
	for c := first.LedHere(); c != nil && i < first.ChainDepth(); c = c.Parent() {
		i++
		for _, f := range c.Frames() {
			l = append(l, v8.StackFrame{Function: f.Function, URL: r.URLOf(f.Script), Line: f.Line + 1, Column: f.Column + 1, Async: true, Script: f.Script.ID, Led: i, Why: c.Description})
		}
	}
	return l
}
