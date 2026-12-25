// Package table is QPACK (RFC 9204) with its dynamic table: the headers that a
// connection has had are kept on both sides, and named by a number after that.
// It is godeep's; github.com/quic-go/qpack only has the static table.
//
// The encoder decides as Chromium's does (quiche/quic/core/qpack), so that a
// connection has the same bytes with the same headers.
package table

import (
	"errors"
	"io"

	"github.com/quic-go/qpack"
	"golang.org/x/net/http2/hpack"
)

// Field is a header.
type Field = qpack.HeaderField

// maxString is quiche's kStringLiteralLengthLimit.
const maxString = 1 << 20

var (
	static       = staticTable()
	staticFields = map[Field]uint64{}
	staticNames  = map[string]uint64{} // the first with that name
)

func init() {
	for i, f := range static {
		if _, ok := staticFields[f]; !ok {
			staticFields[f] = uint64(i)
		}
		if _, ok := staticNames[f.Name]; !ok {
			staticNames[f.Name] = uint64(i)
		}
	}
}

// staticTable has the qpack package decode each entry: it doesn't export them.
func staticTable() []Field {
	var out []Field
	for i := uint64(0); ; i++ {
		next := qpack.NewDecoder().Decode(appendInt([]byte{0, 0}, 0xc0, 6, i))
		f, err := next()
		if err != nil {
			return out
		}
		out = append(out, f)
	}
}

func size(f Field) uint64 { return uint64(len(f.Name)+len(f.Value)) + 32 }

// entries is a dynamic table. Entries have the numbers in which they came,
// from 0; those before dropped are gone.
type entries struct {
	list          []Field
	dropped       uint64
	size, room    uint64 // what is used of what may be
	most          uint64 // for room
	onDrop, onAdd func(f Field, at uint64)
}

func (t *entries) count() uint64 { return t.dropped + uint64(len(t.list)) }

func (t *entries) at(i uint64) (Field, bool) {
	if i < t.dropped || i >= t.count() {
		return Field{}, false
	}
	return t.list[i-t.dropped], true
}

func (t *entries) shrink(to uint64) {
	for t.size > to {
		f := t.list[0]
		if t.onDrop != nil {
			t.onDrop(f, t.dropped)
		}
		t.list[0] = Field{}
		t.list, t.size, t.dropped = t.list[1:], t.size-size(f), t.dropped+1
	}
}

func (t *entries) add(f Field) (uint64, bool) {
	n := size(f)
	if n > t.room {
		return 0, false
	}
	t.shrink(t.room - n)
	i := t.count()
	t.list, t.size = append(t.list, f), t.size+n
	if t.onAdd != nil {
		t.onAdd(f, i)
	}
	return i, true
}

func (t *entries) setRoom(n uint64) bool {
	if n > t.most {
		return false
	}
	t.room = n
	t.shrink(n)
	return true
}

// appendInt is an integer (RFC 7541, 5.1) with n bits in the first byte, of
// which first has the others.
func appendInt(b []byte, first byte, n uint, v uint64) []byte {
	most := uint64(1)<<n - 1
	if v < most {
		return append(b, first|byte(v))
	}
	b = append(b, first|byte(most))
	for v -= most; v >= 128; v >>= 7 {
		b = append(b, byte(v)|0x80)
	}
	return append(b, byte(v))
}

// appendString is a string whose length has n bits in the first byte, after the
// one that says whether it is in Huffman's code: only when that is shorter.
func appendString(b []byte, first byte, n uint, s string) []byte {
	if h := hpack.HuffmanEncodeLength(s); h < uint64(len(s)) {
		return hpack.AppendHuffmanString(appendInt(b, first|1<<n, n, h), s)
	}
	return append(appendInt(b, first, n, uint64(len(s))), s...)
}

var errTooLarge = errors.New("qpack: a number or string is too large")

// readInt gives io.ErrUnexpectedEOF when p ends too early.
func readInt(p []byte, n uint) (uint64, []byte, error) {
	if len(p) == 0 {
		return 0, p, io.ErrUnexpectedEOF
	}
	most := uint64(1)<<n - 1
	v := uint64(p[0]) & most
	if p = p[1:]; v < most {
		return v, p, nil
	}
	for shift := uint(0); len(p) > 0; shift += 7 {
		b := p[0]
		if p = p[1:]; shift > 56 {
			return 0, p, errTooLarge
		}
		v += uint64(b&0x7f) << shift
		if b < 0x80 {
			return v, p, nil
		}
	}
	return 0, p, io.ErrUnexpectedEOF
}

func readString(p []byte, n uint) (string, []byte, error) {
	if len(p) == 0 {
		return "", p, io.ErrUnexpectedEOF
	}
	huffman := p[0]&(1<<n) != 0
	l, p, err := readInt(p, n)
	if err != nil {
		return "", p, err
	}
	if l > maxString {
		return "", p, errTooLarge
	}
	if uint64(len(p)) < l {
		return "", p, io.ErrUnexpectedEOF
	}
	if huffman {
		s, err := hpack.HuffmanDecodeToString(p[:l])
		return s, p[l:], err
	}
	return string(p[:l]), p[l:], nil
}
