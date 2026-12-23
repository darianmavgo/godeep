package value

// The lookup cache remembers where properties were found by the shape of the
// object and the name. It serves the sites in a program that see too many shapes for an inline cache, and all reads and writes with a
// computed name. Without it each needs a hash lookup per prototype.

const lookupCount = 2048 // a power of 2

type lookup struct {
	key    string
	shape  uint32
	epoch  uint32
	slot   int32
	own    bool
	proto  *Object // of the object: its shape does not say
	holder *Object // nil: there is no such property
}

func lookupIndex(shape uint32, key string) uint32 {
	h := shape * 0x9e3779b1
	if n := uint32(len(key)); n > 0 {
		h ^= (n | uint32(key[n-1])<<5 | uint32(key[n/2])<<12 | uint32(key[n/3])<<19) * 0x85ebca6b
	}
	return (h ^ h>>15) % lookupCount
}

// Find looks for key in o and its prototypes. It returns the object that has
// it and the slot, or nil if none does. ok is false when an object with rules
// of its own (Exotic) is in the way, so that Find can't tell.
func (o *Object) Find(key string) (holder *Object, slot int, ok bool) {
	if o.Exotic {
		return nil, 0, false
	}
	t := o.Tree
	if t.found == nil {
		t.found = new([lookupCount]lookup)
	}
	e := &t.found[lookupIndex(o.Shape.ID, key)]
	if e.shape == o.Shape.ID && e.key == key {
		if e.own {
			return o, int(e.slot), true
		}
		if e.epoch == t.epoch && e.proto == o.Proto {
			return e.holder, int(e.slot), true
		}
	}
	if i := o.Shape.Lookup(key); i >= 0 {
		*e = lookup{key: key, shape: o.Shape.ID, slot: int32(i), own: true}
		return o, i, true
	}
	for p := o.Proto; p != nil; p = p.Proto {
		if p.Exotic {
			return nil, 0, false
		}
		p.watched = true
		if i := p.Shape.Lookup(key); i >= 0 {
			*e = lookup{key: key, shape: o.Shape.ID, epoch: t.epoch, slot: int32(i), proto: o.Proto, holder: p}
			return p, i, true
		}
	}
	*e = lookup{key: key, shape: o.Shape.ID, epoch: t.epoch, proto: o.Proto}
	return nil, 0, true
}

// Moved has to be called when o gets another shape, prototype or set of
// rules. What the lookup cache knows about objects that inherit from o may be
// wrong then.
func (o *Object) Moved() {
	if o.watched {
		o.watched = false
		o.Tree.epoch++
	}
}
