package table

import (
	"errors"
	"math"
	"sync"
)

// mostWaiting is quiche's kMaxBytesBufferedByStream: with more instructions that
// the other side hasn't taken, no new ones are given.
const mostWaiting = 64 << 10

// Encoder writes headers. It may be used by several goroutines.
type Encoder struct {
	mu      sync.Mutex
	own     uint64 // what this side allows its table at most
	allowed bool
	t       entries
	fields  map[Field]uint64
	names   map[string]uint64
	blocked uint64 // how many streams may wait for the table
	known   uint64 // so many entries has the other side, for sure
	streams map[int64][]block
	out     []byte
	wake    chan struct{}
}

// block is the oldest and the newest entry that a stream's headers named.
type block struct{ min, max uint64 }

// NewEncoder has a table of at most room bytes. It is empty until Allow.
func NewEncoder(room uint64) *Encoder {
	e := &Encoder{own: room, fields: map[Field]uint64{}, names: map[string]uint64{}, streams: map[int64][]block{}, wake: make(chan struct{}, 1)}
	e.t.onAdd = func(f Field, i uint64) { e.fields[f], e.names[f.Name] = i, i }
	e.t.onDrop = func(f Field, i uint64) {
		if e.fields[f] == i {
			delete(e.fields, f)
		}
		if e.names[f.Name] == i {
			delete(e.names, f.Name)
		}
	}
	return e
}

// Allow is for the settings of the other side: how large its table may be, and
// how many streams may wait for it.
func (e *Encoder) Allow(room, blocked uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.allowed {
		return
	}
	e.allowed, e.t.most, e.blocked = true, room, blocked
	n := min(room, e.own)
	e.t.setRoom(n)
	e.out = appendInt(e.out, 0x20, 5, n)
	// It goes with the next headers.
}

// Instructions are those for the encoder's stream since the last call.
func (e *Encoder) Instructions() []byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	b := e.out
	e.out = nil
	return b
}

// Wake has something when there are Instructions.
func (e *Encoder) Wake() <-chan struct{} { return e.wake }

type line struct {
	first byte
	bits  uint
	index uint64
	dyn   bool // index is one of the dynamic table
	name  string
	value string
	kind  uint8
}

const (
	indexed = iota
	named
	literal
)

// Encode gives the headers of a stream. waiting are the bytes of earlier
// Instructions that the network hasn't taken yet.
func (e *Encoder) Encode(stream int64, fields []Field, waiting int) []byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	before := len(e.out)
	write := waiting+before <= mostWaiting
	refs := block{min: math.MaxUint64}
	mayBlock := e.mayBlock(stream)
	keep := min(e.oldest(), e.known) // the first that has to stay
	draining := e.draining()

	lines := make([]line, 0, len(fields))
	refer := func(i uint64) {
		refs.min, refs.max = min(refs.min, i), max(refs.max, i)
	}
	entry := func(i uint64) { // the entry says it all
		refer(i)
		lines = append(lines, line{kind: indexed, index: i, dyn: true})
	}
	fits := func(f Field, before uint64) bool { return mayBlock && size(f) <= e.roomBefore(before) && write }

	for _, f := range fields {
		f = Field{Name: f.Name, Value: f.Value}
		if i, ok := staticFields[f]; ok {
			lines = append(lines, line{kind: indexed, index: i})
			continue
		}
		tried, isTried := e.fields[f]
		if isTried {
			switch {
			case tried >= draining:
				if mayBlock || tried < e.known {
					entry(tried)
					keep = min(keep, tried)
					continue
				}
			case fits(f, min(keep, tried)):
				e.out = appendInt(e.out, 0, 5, e.t.count()-1-tried)
				i, _ := e.t.add(f)
				entry(i)
				keep = min(keep, tried)
				continue
			}
		}
		if i, ok := staticNames[f.Name]; ok {
			if fits(f, keep) {
				e.out = appendString(appendInt(e.out, 0xc0, 6, i), 0, 7, f.Value)
				i, _ := e.t.add(f)
				entry(i)
				keep = min(keep, i)
				continue
			}
			lines = append(lines, line{kind: named, index: i, value: f.Value})
			continue
		}
		i, ok := e.names[f.Name]
		switch {
		case ok && isTried && i == tried:
			// It couldn't be used just now.
		case ok:
			if fits(f, min(keep, i)) {
				e.out = appendString(appendInt(e.out, 0x80, 6, e.t.count()-1-i), 0, 7, f.Value)
				n, _ := e.t.add(f)
				entry(n)
				keep = min(keep, i)
				continue
			}
			if (mayBlock || i < e.known) && i >= draining {
				refer(i)
				lines = append(lines, line{kind: named, index: i, dyn: true, value: f.Value})
				keep = min(keep, i)
				continue
			}
		case fits(f, keep):
			e.out = appendString(appendString(e.out, 0x40, 5, f.Name), 0, 7, f.Value)
			i, _ := e.t.add(f)
			entry(i)
			keep = min(keep, i)
			continue
		}
		lines = append(lines, line{kind: literal, name: f.Name, value: f.Value})
	}
	if len(e.out) > 0 && write {
		select {
		case e.wake <- struct{}{}:
		default:
		}
	}

	// The entries are named by how far they are before the newest of them.
	base, count := uint64(0), uint64(0)
	if refs.min != math.MaxUint64 {
		base = refs.max + 1
		count = base%(2*(e.t.most/32)) + 1
		e.streams[stream] = append(e.streams[stream], refs)
	}
	b := append(appendInt(nil, 0, 8, count), 0)
	for _, l := range lines {
		static := byte(1)
		if l.dyn {
			static, l.index = 0, base-1-l.index
		}
		switch l.kind {
		case indexed:
			b = appendInt(b, 0x80|static<<6, 6, l.index)
		case named:
			b = appendString(appendInt(b, 0x40|static<<4, 4, l.index), 0, 7, l.value)
		case literal:
			b = appendString(appendString(b, 0x20, 3, l.name), 0, 7, l.value)
		}
	}
	return b
}

// mayBlock says whether a stream may name entries that the other side may not
// have yet: it then waits for them.
func (e *Encoder) mayBlock(stream int64) bool {
	n := uint64(0)
	for id, blocks := range e.streams {
		for _, b := range blocks {
			if b.max >= e.known {
				if n++; id == stream {
					return true
				}
				break
			}
		}
	}
	return n < e.blocked
}

// oldest is the first entry that headers on their way name.
func (e *Encoder) oldest() uint64 {
	first := uint64(math.MaxUint64)
	for _, blocks := range e.streams {
		for _, b := range blocks {
			first = min(first, b.min)
		}
	}
	return first
}

// roomBefore is how large a new entry can be while those from i on stay.
func (e *Encoder) roomBefore(i uint64) uint64 {
	if i > e.t.count() {
		return e.t.room
	}
	n := e.t.room - e.t.size
	for k, f := range e.t.list {
		if e.t.dropped+uint64(k) >= i {
			break
		}
		n += size(f)
	}
	return n
}

// draining is the first entry that new headers may name: those of the oldest
// quarter of the table are given up.
func (e *Encoder) draining() uint64 {
	want, have := e.t.room/4, e.t.room-e.t.size
	i := e.t.dropped
	for _, f := range e.t.list {
		if have >= want {
			break
		}
		have += size(f)
		i++
	}
	return i
}

var errDecoderStream = errors.New("qpack: the decoder's stream says what can't be")

// Answer takes what the other side's decoder said, and gives back the end of p,
// which isn't complete yet.
func (e *Encoder) Answer(p []byte) ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for len(p) > 0 {
		bits := uint(6)
		if p[0]&0x80 != 0 {
			bits = 7
		}
		v, rest, err := readInt(p, bits)
		if errors.Is(err, errTooLarge) {
			return p, err
		} else if err != nil {
			return p, nil
		}
		switch id := int64(v); {
		case p[0]&0x80 != 0:
			blocks := e.streams[id]
			if len(blocks) == 0 {
				return p, errDecoderStream
			}
			e.known = max(e.known, blocks[0].max+1)
			if len(blocks) == 1 {
				delete(e.streams, id)
			} else {
				e.streams[id] = blocks[1:]
			}
		case p[0]&0x40 != 0:
			delete(e.streams, id)
		default:
			if v == 0 || v > e.t.count()-e.known {
				return p, errDecoderStream
			}
			e.known += v
		}
		p = rest
	}
	return nil, nil
}
