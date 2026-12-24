package avd

import (
	"encoding/binary"

	"godeep/drivers/apple/dart"
	"godeep/kernel/dma"
)

// How much of the scratch buffers the decoder uses isn't documented. If one is
// too small, what it writes past the end must not reach another driver's
// memory: each buffer is mapped by itself, with spill bytes after it that
// nobody uses and an unmapped guard after those. What is written into the
// spill is found when the buffer is freed; what goes further is a DART fault.
const (
	spill = 64 << 10
	guard = 1 << 20

	untouched = 0xa5c3_5a3c_96f0_0f69
)

// room is a buffer for the decoder that isn't a picture.
type room struct {
	Bytes []byte // without the spill
	Bus   uint64
	name  string
	buf   *dma.Buffer
}

// room allocates and maps a zeroed buffer.
func (c *Codec) room(name string, size int) (*room, error) {
	size = up(size, 8)
	b, err := c.alloc.Alloc(up(size+spill, dart.PageSize), dart.PageSize)
	if err != nil {
		return nil, err
	}
	mark(b.Bytes[size:])
	c.mapMu.Lock()
	defer c.mapMu.Unlock()
	at, ok := c.low.take(uint64(b.Size()) + guard)
	if !ok {
		b.Free()
		return nil, dma.ErrNoMemory
	}
	b.Bus = at
	if err = c.tables.Map(b.Phys, b.Size(), at); err == nil {
		err = c.dart.Invalidate(c.stream)
	}
	if err != nil {
		c.kept = append(c.kept, b) // and its address: what is mapped isn't known
		return nil, err
	}
	return &room{Bytes: b.Bytes[:size:size], Bus: at, name: name, buf: b}, nil
}

// leave unmaps and frees buffers, none of which the decoder uses any more. nil
// is none.
func (c *Codec) leave(rooms ...*room) {
	c.mapMu.Lock()
	defer c.mapMu.Unlock()
	var gone []*room
	for _, r := range rooms {
		if r == nil {
			continue
		}
		if c.broken.Load() != nil { // it may still be writing
			c.kept = append(c.kept, r.buf)
			continue
		}
		c.checkSpill(r.name, r.buf.Bytes[len(r.Bytes):])
		c.tables.Unmap(r.buf.Size(), r.Bus)
		gone = append(gone, r)
	}
	if len(gone) == 0 {
		return
	}
	err := c.dart.Invalidate(c.stream)
	for _, r := range gone {
		if err != nil {
			c.kept = append(c.kept, r.buf)
			continue
		}
		c.low.give(r.Bus)
		r.buf.Free()
	}
}

// checkSpill tells if the decoder has written past the end of a buffer.
func (c *Codec) checkSpill(name string, b []byte) {
	if n := spilt(b); n > 0 {
		c.spills.Add(1)
		c.logf("the decoder wrote %d bytes or more past the end of %s: it must be larger", n, name)
	}
}

// mark fills b, whose length is a multiple of 8.
func mark(b []byte) {
	for i := 0; i+8 <= len(b); i += 8 {
		binary.LittleEndian.PutUint64(b[i:], untouched)
	}
}

// spilt is how far into b, which mark has filled, something was written.
func spilt(b []byte) int {
	for i := len(b) - 8; i >= 0; i -= 8 {
		if binary.LittleEndian.Uint64(b[i:]) != untouched {
			return i + 8
		}
	}
	return 0
}
