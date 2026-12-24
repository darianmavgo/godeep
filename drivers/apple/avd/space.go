package avd

import "slices"

// space hands out ranges of device addresses for the picture buffers. They
// come from the Go heap, which can be anywhere in more than 4 GB of RAM, so
// an address made from part of the physical one could belong to two buffers.
type space struct {
	from, to uint64
	taken    []span // sorted, apart
}

type span struct{ at, end uint64 }

// take returns where a free range of size bytes is, a multiple of the DART's
// page. ok is false if there is none.
func (s *space) take(size uint64) (at uint64, ok bool) {
	at = s.from
	i := 0
	for ; i < len(s.taken) && s.taken[i].at-at < size; i++ {
		at = s.taken[i].end
	}
	if s.to-at < size {
		return 0, false
	}
	s.taken = slices.Insert(s.taken, i, span{at, at + size})
	return at, true
}

// give returns the range that starts at at.
func (s *space) give(at uint64) {
	s.taken = slices.DeleteFunc(s.taken, func(x span) bool { return x.at == at })
}
