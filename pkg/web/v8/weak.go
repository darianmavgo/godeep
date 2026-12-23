package v8

import (
	"sync"
	"sync/atomic"
	"weak"

	"godeep/pkg/web/v8/value"
)

// keepDuringJob keeps v until the host's current call and the microtasks
// after it are over, so that a WeakRef does not change under a script.
func (iso *Isolate) keepDuringJob(v V) {
	if v.Kind() == kindUndef {
		return
	}
	if iso.kept == nil {
		iso.kept = map[V]struct{}{}
	}
	iso.kept[v] = struct{}{}
}

// registry is a FinalizationRegistry. Its cells hold what the cleanup
// callback gets, not the targets.
type registry struct {
	cleanup V
	cells   map[int]V
	next    int
	tokens  *value.JSWeakMap // unregister token: the cells it is for
	due     *collected
	self    weak.Pointer[registry]
}

// collected lists the cells whose targets have been collected. The runtime's
// goroutines add to it.
type collected struct {
	any  atomic.Bool
	mu   sync.Mutex
	list []collectedCell
}

type collectedCell struct {
	r    weak.Pointer[registry]
	cell int
}

type tokenCells struct{ cells []int }

func newRegistry(iso *Isolate, cleanup V) *registry {
	r := &registry{cleanup: cleanup, cells: map[int]V{}, tokens: value.NewJSWeakMap(), due: iso.collected}
	r.self = weak.Make(r)
	return r
}

func (r *registry) register(target, held, token V) {
	r.next++
	c := collectedCell{r.self, r.next}
	r.cells[c.cell] = held
	if token.Kind() != kindUndef {
		v, ok := r.tokens.Get(token)
		if !ok {
			v = value.FromObject(&value.Object{Data: &tokenCells{}})
			r.tokens.Set(token, v)
		}
		t := v.Obj().Data.(*tokenCells)
		t.cells = append(t.cells, c.cell)
	}
	due := r.due
	value.OnCollect(target, func() {
		due.mu.Lock()
		due.list = append(due.list, c)
		due.mu.Unlock()
		due.any.Store(true)
	})
}

func (r *registry) unregister(token V) bool {
	v, ok := r.tokens.Get(token)
	if !ok {
		return false
	}
	r.tokens.Delete(token)
	found := false
	for _, c := range v.Obj().Data.(*tokenCells).cells {
		if _, ok := r.cells[c]; ok {
			delete(r.cells, c)
			found = true
		}
	}
	return found
}

// finalize queues the cleanup callbacks for targets that are gone.
func (iso *Isolate) finalize() {
	if !iso.collected.any.Swap(false) {
		return
	}
	iso.collected.mu.Lock()
	l := iso.collected.list
	iso.collected.list = nil
	iso.collected.mu.Unlock()
	for _, c := range l {
		r := c.r.Value()
		if r == nil {
			continue
		}
		held, ok := r.cells[c.cell]
		if !ok {
			continue
		}
		delete(r.cells, c.cell)
		iso.EnqueueMicrotask(func(ctx Ctx) {
			_, _ = iso.Call(ctx, r.cleanup, V{}, []V{held})
		})
	}
}

// Tasks counts the times that the host has let the microtasks run out.
func (iso *Isolate) Tasks() uint64 { return iso.tasks }
