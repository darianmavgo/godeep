package value

import "slices"

// Snapshot is what an Object had at one time, whatever happens to it later.
type Snapshot struct {
	entries []propEntry
	slots   []Value
}

// Snapshot costs one copy of the slots.
func (o *Object) Snapshot() Snapshot {
	n := min(len(o.Shape.entries), len(o.Slots))
	s := Snapshot{o.Shape.entries[:n:n], slices.Clone(o.Slots[:n])}
	if o.Shape.dict { // which is edited in place
		s.entries = slices.Clone(s.entries)
	}
	return s
}

// Functions calls f with the functions among the properties, and with the
// getters and setters, for which the kind is 'g' or 's' and not 0.
func (s Snapshot) Functions(f func(key string, kind byte, fn Value)) {
	give := func(key string, kind byte, v Value) {
		if v.IsCallable() {
			f(key, kind, v)
		}
	}
	for i, e := range s.entries {
		switch {
		case e.flags&deletedProp != 0:
		case e.flags&AccessorProp != 0:
			a := s.slots[i].Acc()
			give(e.key, 'g', a.Get)
			give(e.key, 's', a.Set)
		default:
			give(e.key, 0, s.slots[i])
		}
	}
}
