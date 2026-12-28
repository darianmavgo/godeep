package v8

import (
	"runtime/metrics"
	"slices"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Allocations says which functions allocate how much, for "Allocation sampling" in the
// developer tools. V8 looks who it is each time that it has given out so many bytes
// (SamplingHeapProfiler). Go has no such hook, so here scripts look at each call and in
// their loops how much the heap has given out. If it is enough, that is put down to the
// function that ran since the look before. So it is an estimate: it has what is garbage
// by the end, too, and what the rest of godeep allocates in the same moment. While no
// one records, nothing looks.
//
// All of it is for the goroutine of the Isolate.
type Allocations struct {
	iso     *Isolate
	tree    *Profile
	most    int    // functions of a stack
	every   uint64 // bytes
	heap    [1]metrics.Sample
	last    uint64            // that had been given out when the last sample was taken
	fns     []*value.Function // the stack at the last look, the outermost first
	samples []Allocated
}

// Allocated is one sample: how much, and the id of the node.
type Allocated struct {
	Bytes uint64
	Node  int
}

// NewAllocations begins to look at iso, which may be nil. A sample is of so many bytes at
// least and has most functions.
func NewAllocations(iso *Isolate, every uint64, most int) *Allocations {
	a := &Allocations{tree: NewProfile(), most: min(most, profileDepth), every: every}
	a.heap[0].Name = "/gc/heap/allocs:bytes"
	a.On(iso)
	return a
}

// On goes over to iso, which may be nil.
func (a *Allocations) On(iso *Isolate) {
	if a.iso != nil {
		a.iso.OnAsk(AskHeap, nil)
		a.iso.Unask(AskHeap)
		a.iso.given = nil
		a.iso.listen()
	}
	if a.iso, a.fns = iso, nil; iso != nil {
		a.last = a.given()
		iso.given = a
		iso.listen()
		iso.OnAsk(AskHeap, func(Ctx) error {
			calls := iso.calls&0xff == 0 // from EnterCall, not a loop
			a.next()
			a.look(calls)
			return nil
		})
		a.next()
	}
}

func (a *Allocations) given() uint64 {
	metrics.Read(a.heap[:])
	if a.heap[0].Value.Kind() != metrics.KindUint64 {
		return a.last
	}
	return a.heap[0].Value.Uint64()
}

// next has loops and EnterCall look the next time, too. Enter does it anyway (hears).
func (a *Allocations) next() {
	a.iso.Ask(AskHeap)
	a.iso.calls |= 0xff
}

// look is asked by the engine. calls: the function on top is only about to run.
func (a *Allocations) look(calls bool) {
	top := a.iso.top
	if calls && top != nil {
		top = top.Up
	}
	given := a.given()
	switch n := given - a.last; {
	case top == nil: // a task begins: what was before it isn't the script's
		a.last = given
	case given > a.last && n >= a.every:
		if at := a.tree.stack(a.ran(top, calls)); at != profileRoot {
			a.samples = append(a.samples, Allocated{n, at + 1})
		}
		a.last = a.given() // without what this has taken
	}
	if calls {
		top = a.iso.top
	}
	if top != nil {
		a.keep(top)
	}
}

// keep has top's function as the innermost of fns.
func (a *Allocations) keep(top *ignition.CallInfo) {
	n := top.Depth + 1
	if n > len(a.fns)+1 { // these began before it looked
		a.fns = append(a.fns, make([]*value.Function, n-len(a.fns))...)
		for c := top; c != nil; c = c.Up {
			if c.Depth < n {
				a.fns[c.Depth] = c.Fn
			}
		}
	}
	a.fns = append(a.fns[:n-1], top.Fn)
}

// ran is the stack of the function that ran since the look before, the outermost first: top,
// unless one that top has called has returned since.
func (a *Allocations) ran(top *ignition.CallInfo, calls bool) (l []*value.Function) {
	add := func(fn *value.Function) {
		if fn != nil && fn.Bytecode != nil && !a.iso.hiddenFrame(fn) {
			l = append(l, fn)
		}
	}
	if n := top.Depth + 1; calls && n < len(a.fns) {
		for _, fn := range a.fns {
			add(fn)
		}
	} else {
		for c := top; c != nil; c = c.Up {
			add(c.Fn)
		}
		slices.Reverse(l)
	}
	return l[max(0, len(l)-a.most):]
}

// Seen is the tree of the functions and all samples until now.
func (a *Allocations) Seen() ([]ProfileNode, []Allocated) {
	tree, _ := a.tree.Tree()
	return tree, a.samples
}
