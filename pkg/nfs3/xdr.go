package nfs3

import (
	"encoding/binary"
	"errors"
)

// XDR (RFC 4506): big-endian 32-bit units, variable-length data padded to a
// multiple of four bytes with zeros.

var errShort = errors.New("nfs3: xdr: short or malformed buffer")

// pad is the number of zero bytes that follow n bytes of opaque data.
func pad(n int) int { return (4 - n%4) % 4 }

type xdrWriter struct{ b []byte }

func (w *xdrWriter) u32(v uint32) { w.b = binary.BigEndian.AppendUint32(w.b, v) }
func (w *xdrWriter) u64(v uint64) { w.b = binary.BigEndian.AppendUint64(w.b, v) }

func (w *xdrWriter) boolean(v bool) {
	if v {
		w.u32(1)
	} else {
		w.u32(0)
	}
}

// fixed writes fixed-length opaque data (no length word) and its padding.
func (w *xdrWriter) fixed(p []byte) {
	w.b = append(w.b, p...)
	for i := pad(len(p)); i > 0; i-- {
		w.b = append(w.b, 0)
	}
}

// opaque writes variable-length opaque data: length word, bytes, padding.
func (w *xdrWriter) opaque(p []byte) {
	w.u32(uint32(len(p)))
	w.fixed(p)
}

func (w *xdrWriter) str(s string) {
	w.u32(uint32(len(s)))
	w.b = append(w.b, s...)
	for i := pad(len(s)); i > 0; i-- {
		w.b = append(w.b, 0)
	}
}

// xdrReader decodes from a byte slice. The first failure sticks in err and
// every later read returns zero values, so callers check err once.
type xdrReader struct {
	b   []byte
	err error
}

func (r *xdrReader) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if n < 0 || n > len(r.b) {
		r.err = errShort
		r.b = nil
		return nil
	}
	p := r.b[:n:n]
	r.b = r.b[n:]
	return p
}

func (r *xdrReader) u32() uint32 {
	p := r.take(4)
	if p == nil {
		return 0
	}
	return binary.BigEndian.Uint32(p)
}

func (r *xdrReader) u64() uint64 {
	p := r.take(8)
	if p == nil {
		return 0
	}
	return binary.BigEndian.Uint64(p)
}

func (r *xdrReader) boolean() bool {
	v := r.u32()
	if v > 1 && r.err == nil {
		r.err = errShort
	}
	return v == 1
}

// fixed reads n bytes of fixed-length opaque data and its padding.
func (r *xdrReader) fixed(n int) []byte {
	p := r.take(n)
	r.take(pad(n))
	if r.err != nil {
		return nil
	}
	return p
}

// opaque reads variable-length opaque data of at most max bytes. The length
// is checked against max and the remaining buffer before anything is
// allocated, so a hostile length word cannot force a large allocation.
func (r *xdrReader) opaque(max int) []byte {
	n := r.u32()
	if r.err != nil {
		return nil
	}
	if uint64(n) > uint64(max) {
		r.err = errShort
		return nil
	}
	return r.fixed(int(n))
}

func (r *xdrReader) str(max int) string { return string(r.opaque(max)) }
