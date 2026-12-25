package js

import "godeep/pkg/web/v8"

// StackFrames are the functions of the page that run now, at most limit. It's for
// what a script calls: on the goroutine of the page.
func (r *Runtime) StackFrames(limit int) []v8.StackFrame {
	if r == nil || r.v8iso == nil {
		return nil
	}
	return r.v8iso.StackFrames(limit)
}
