// Package jxl decodes JPEG XL pictures (ISO/IEC 18181) in plain Go: still
// pictures and moving ones, lossless and lossy, with transparency.
package jxl

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/bits"
)

// ErrShort says that the data ends before the picture does.
var ErrShort = errors.New("jxl: the data ends too early")

// failure carries an error up to the function that a caller called.
type failure struct{ err error }

// fail stops decoding with an error.
func fail(format string, args ...any) {
	panic(failure{fmt.Errorf("jxl: "+format, args...)})
}

// check stops decoding unless ok.
func check(ok bool, format string, args ...any) {
	if !ok {
		fail(format, args...)
	}
}

// caught turns a panic of this package into an error. An index out of range in
// broken data becomes an error too.
func caught(err *error) {
	switch r := recover().(type) {
	case nil:
	case failure:
		*err = r.err
	case error:
		*err = fmt.Errorf("jxl: broken data: %w", r)
	default:
		panic(r)
	}
}

// bitReader reads bits, the lowest of each byte first. Past the end of the data
// it reads zeros and remembers it; done reports that.
type bitReader struct {
	data []byte
	pos  int    // the next byte that goes into buf
	buf  uint64 // bits not read yet
	n    uint   // how many
	over int    // bits read past the end
}

func newBits(data []byte) *bitReader { return &bitReader{data: data} }

func (b *bitReader) fill() {
	if b.pos+8 <= len(b.data) {
		b.buf |= binary.LittleEndian.Uint64(b.data[b.pos:]) << b.n
		took := (63 - b.n) >> 3
		b.pos += int(took)
		b.n += took * 8
		return
	}
	for b.n <= 56 && b.pos < len(b.data) {
		b.buf |= uint64(b.data[b.pos]) << b.n
		b.pos++
		b.n += 8
	}
}

// peek returns the next n bits, at most 32, and leaves them.
func (b *bitReader) peek(n uint) uint32 {
	if b.n < n {
		b.fill()
	}
	return uint32(b.buf & (1<<n - 1))
}

// skip leaves out n bits that peek has shown.
func (b *bitReader) skip(n uint) {
	if n > b.n {
		b.over += int(n - b.n)
		b.buf, b.n = 0, 0
		return
	}
	b.buf >>= n
	b.n -= n
}

// read returns the next n bits, at most 32.
func (b *bitReader) read(n uint) uint32 {
	v := b.peek(n)
	b.skip(n)
	return v
}

func (b *bitReader) bool() bool { return b.read(1) != 0 }

// at says how many bits are read.
func (b *bitReader) at() int { return b.pos*8 - int(b.n) + b.over }

// left says how many bits are left.
func (b *bitReader) left() int { return len(b.data)*8 - b.at() }

// jump leaves out n bits, any number.
func (b *bitReader) jump(n int) {
	at := b.at() + n
	if n < 0 || at > len(b.data)*8 {
		panic(failure{ErrShort})
	}
	b.pos, b.buf, b.n = at>>3, 0, 0
	if at&7 != 0 {
		b.read(uint(at & 7))
	}
}

// align goes on to the next whole byte. The bits between have to be zero.
func (b *bitReader) align() {
	if n := uint(-b.at() & 7); n > 0 {
		check(b.read(n) == 0, "padding isn't zero")
	}
}

// done stops decoding when more was read than there is.
func (b *bitReader) done() {
	if b.over > 0 {
		panic(failure{ErrShort})
	}
}

// way is one of the four ways of a number: base plus the value of n bits.
type way struct {
	n    uint
	base uint32
}

func val(v uint32) way             { return way{0, v} }
func nbits(n uint) way             { return way{n, 0} }
func plus(n uint, base uint32) way { return way{n, base} }
func (b *bitReader) u32(w ...way) uint32 {
	c := w[b.read(2)]
	return b.read(c.n) + c.base
}

// enum reads a number that stands for one of a list.
func (b *bitReader) enum() uint32 { return b.u32(val(0), val(1), plus(4, 2), plus(6, 18)) }

func (b *bitReader) u64() uint64 {
	switch b.read(2) {
	case 0:
		return 0
	case 1:
		return 1 + uint64(b.read(4))
	case 2:
		return 17 + uint64(b.read(8))
	}
	v, shift := uint64(b.read(12)), uint(12)
	for b.bool() {
		if shift == 60 {
			v |= uint64(b.read(4)) << shift
			break
		}
		v |= uint64(b.read(8)) << shift
		shift += 8
	}
	return v
}

func (b *bitReader) f16() float32 {
	v := b.read(16)
	e := v >> 10 & 31
	check(e != 31, "a number isn't finite")
	m := float64(v & 1023)
	var f float64
	if e == 0 {
		f = math.Ldexp(m, -24)
	} else {
		f = math.Ldexp(m+1024, int(e)-25)
	}
	if v>>15 != 0 {
		f = -f
	}
	return float32(f)
}

// extensions leaves out what later versions of the format add to a header.
func (b *bitReader) extensions() {
	which := b.u64()
	total := uint64(0)
	for i := 0; i < 64; i++ {
		if which>>i&1 != 0 {
			n := b.u64()
			total += n
			check(n < 1<<40 && total < 1<<40, "an extension is too large")
		}
	}
	b.done()
	b.jump(int(total))
}

func ceilLog2(v uint32) uint {
	if v <= 1 {
		return 0
	}
	return uint(bits.Len32(v - 1))
}

func ceilDiv(a, b int) int { return (a + b - 1) / b }

// unsign gives a number its sign: 0, -1, 1, -2, 2 and so on.
func unsign(v uint32) int32 { return int32(v>>1) ^ -int32(v&1) }

// enough stops decoding if what is there isn't enough.
func enough(ok bool) {
	if !ok {
		panic(failure{ErrShort})
	}
}
