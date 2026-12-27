package js

import (
	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/value"
)

// StartCoverage begins to count which functions run; see v8.Isolate.StartCoverage.
// fresh says that no script of the page has run yet.
func (r *Runtime) StartCoverage(counts, blocks, fresh bool) {
	var fns []*value.Function
	if !fresh {
		h := value.NewHeap(nil)
		h.Functions = func(f *value.Function) { fns = append(fns, f) }
		r.v8iso.TakeHeap(h, []value.HeapValue{{Name: "internals", V: r.internalVal}}, nil, nil)
	}
	r.v8iso.StartCoverage(counts, blocks, fns)
}

// StopCoverage ends that, and Coverage is what has run since it was asked last.
func (r *Runtime) StopCoverage()                         { r.v8iso.StopCoverage() }
func (r *Runtime) Coverage() ([]v8.ScriptCoverage, bool) { return r.v8iso.Coverage() }

// EndNatives is v8.Isolate's: what is global from now on is the page's.
func (r *Runtime) EndNatives() { r.v8iso.EndNatives() }

// BestCoverage is v8.Isolate.BestCoverage.
func (r *Runtime) BestCoverage() []v8.ScriptCoverage { return r.v8iso.BestCoverage() }
