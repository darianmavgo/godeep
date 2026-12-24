// Package flac decodes FLAC (RFC 9639): the frames that .flac, Ogg, MP4 and
// Matroska files hold.
package flac

import (
	"encoding/binary"
	"errors"
	"math/bits"
)

// Info is what a stream says about itself (8.2, STREAMINFO).
type Info struct {
	MinBlock, MaxBlock   int // samples in a frame, but for the last one
	Rate, Channels, Bits int
	Samples              int64    // 0 if it isn't known
	MD5                  [16]byte // of the samples, zero if it isn't known
}

// Marker begins a file.
const Marker = "fLaC"

var (
	errInfo  = errors.New("flac: no description of the stream")
	errFrame = errors.New("flac: a damaged frame")
)

// ParseInfo reads STREAMINFO: by itself, with the head of its block before
// it, or as a file (fLaC) or an MP4's dfLa box has it.
func ParseInfo(b []byte) (Info, error) {
	if len(b) >= 4 && (string(b[:4]) == Marker || len(b) >= 42 && binary.BigEndian.Uint32(b) == 0) { // the box's version
		b = b[4:]
	}
	if len(b) >= 38 && b[0]&0x7f == 0 && b[1] == 0 && b[2] == 0 && b[3] == 34 {
		b = b[4:]
	}
	if len(b) < 34 {
		return Info{}, errInfo
	}
	v := binary.BigEndian.Uint64(b[10:])
	i := Info{MinBlock: int(b[0])<<8 | int(b[1]), MaxBlock: int(b[2])<<8 | int(b[3]),
		Rate: int(v >> 44), Channels: int(v>>41&7) + 1, Bits: int(v>>36&31) + 1, Samples: int64(v & (1<<36 - 1))}
	copy(i.MD5[:], b[18:34])
	if i.Rate == 0 || i.Bits < 4 || i.MaxBlock < 16 {
		return Info{}, errInfo
	}
	return i, nil
}

// Header is the beginning of a frame (9.1).
type Header struct {
	Size     int // of the header, in bytes
	Block    int // samples
	Rate     int
	Channels int
	Bits     int
	At       int64 // the frame's first sample

	stereo int // 8 left and side, 9 side and right, 10 middle and side
}

// MaxHeader is how long a header is at most.
const MaxHeader = 16

// ParseHeader reads the header that b begins with, which has a checksum.
func ParseHeader(b []byte, info *Info) (h Header, ok bool) {
	if len(b) < 6 || b[0] != 0xff || b[1]&0xfe != 0xf8 || b[3]&1 != 0 {
		return h, false
	}
	block, rate, channels, depth := b[2]>>4, b[2]&15, int(b[3]>>4), b[3]>>1&7
	if block == 0 || rate == 15 || channels > 10 || depth == 3 {
		return h, false
	}
	// The number, coded as UTF-8 does.
	n := bits.LeadingZeros8(^b[4])
	number := int64(b[4])
	at := 5
	if n > 0 {
		if n == 1 || n == 8 || len(b) < 4+n {
			return h, false
		}
		number &= 1<<(7-n) - 1
		for ; at < 4+n; at++ {
			if b[at]&0xc0 != 0x80 {
				return h, false
			}
			number = number<<6 | int64(b[at]&0x3f)
		}
	}
	extra := func(n int) (v int) {
		if len(b) < at+n {
			at = len(b)
			return 0
		}
		for ; n > 0; n-- {
			v, at = v<<8|int(b[at]), at+1
		}
		return v
	}
	switch {
	case block == 1:
		h.Block = 192
	case block <= 5:
		h.Block = 144 << block
	case block == 6:
		h.Block = extra(1) + 1
	case block == 7:
		h.Block = extra(2) + 1
	default:
		h.Block = 1 << block
	}
	switch rate {
	case 0:
		h.Rate = info.Rate
	case 12:
		h.Rate = extra(1) * 1000
	case 13:
		h.Rate = extra(2)
	case 14:
		h.Rate = extra(2) * 10
	default:
		h.Rate = [12]int{0, 88200, 176400, 192000, 8000, 16000, 22050, 24000, 32000, 44100, 48000, 96000}[rate]
	}
	if h.Bits = [8]int{info.Bits, 8, 12, 0, 16, 20, 24, 32}[depth]; h.Rate == 0 {
		return h, false
	}
	if h.Channels = channels + 1; channels >= 8 {
		h.Channels, h.stereo = 2, channels
	}
	if at >= len(b) || crc8(b[:at]) != b[at] {
		return h, false
	}
	h.Size = at + 1
	if h.At = number; b[1]&1 == 0 { // frames are counted, not samples
		h.At *= int64(max(info.MaxBlock, 1))
	}
	return h, true
}

func crc8(b []byte) (c byte) {
	for _, v := range b {
		c ^= v
		for range 8 {
			c = c<<1 ^ c>>7*7
		}
	}
	return c
}

var crcTable = func() (t [256]uint16) {
	for i := range t {
		c := uint16(i) << 8
		for range 8 {
			c = c<<1 ^ c>>15*0x8005
		}
		t[i] = c
	}
	return t
}()

// Checksum goes on from c over b. That of a whole frame is 0.
func Checksum(c uint16, b []byte) uint16 {
	for _, v := range b {
		c = c<<8 ^ crcTable[byte(c>>8)^v]
	}
	return c
}

// Decoder decodes the frames of a stream.
type Decoder struct {
	Info
	samples [8][]int32
	side    []int64
	coded   []int64
}

// Decode gives a frame's samples by channel, of h.Bits bits. They are valid
// until the next call.
func (d *Decoder) Decode(b []byte) (out [][]int32, h Header, err error) {
	h, ok := ParseHeader(b, &d.Info)
	if !ok || Checksum(0, b) != 0 {
		return nil, h, errFrame
	}
	r := reader{b: b[h.Size:]}
	if len(d.coded) < 2*h.Block {
		d.coded = make([]int64, 2*h.Block)
	}
	for c := range h.Channels {
		if len(d.samples[c]) < h.Block {
			d.samples[c] = make([]int32, h.Block)
		}
		out = append(out, d.samples[c][:h.Block])
	}
	if h.stereo == 0 {
		for _, to := range out {
			s := d.coded[:h.Block]
			if !r.channel(s, h.Bits) {
				return nil, h, errFrame
			}
			for i, v := range s {
				to[i] = int32(v)
			}
		}
		return out, h, nil
	}
	first, second := d.coded[:h.Block], d.coded[h.Block:2*h.Block]
	if !r.channel(first, h.Bits+b2i(h.stereo == 9)) || !r.channel(second, h.Bits+b2i(h.stereo != 9)) {
		return nil, h, errFrame
	}
	left, right := out[0], out[1]
	for i, a := range first {
		b := second[i]
		switch h.stereo {
		case 8:
			b = a - b
		case 9:
			a += b
		default:
			m := a<<1 | b&1
			a, b = (m+b)>>1, (m-b)>>1
		}
		left[i], right[i] = int32(a), int32(b)
	}
	return out, h, nil
}

func b2i(v bool) int {
	if v {
		return 1
	}
	return 0
}

// channel reads a subframe (9.2).
func (r *reader) channel(s []int64, depth int) bool {
	kind := int(r.bits(8))
	if kind&0x80 != 0 {
		return false
	}
	wasted := 0
	if kind&1 != 0 {
		wasted = r.zeros() + 1
	}
	if depth -= wasted; depth <= 0 {
		return false
	}
	switch kind >>= 1; {
	case kind == 0:
		v := r.signed(depth)
		for i := range s {
			s[i] = v
		}
	case kind == 1:
		for i := range s {
			s[i] = r.signed(depth)
		}
	case kind >= 8 && kind <= 12:
		n := kind - 8
		if n > len(s) {
			return false
		}
		for i := range n {
			s[i] = r.signed(depth)
		}
		if !r.residual(s, n) {
			return false
		}
		switch n {
		case 1:
			for i := 1; i < len(s); i++ {
				s[i] += s[i-1]
			}
		case 2:
			for i := 2; i < len(s); i++ {
				s[i] += 2*s[i-1] - s[i-2]
			}
		case 3:
			for i := 3; i < len(s); i++ {
				s[i] += 3*(s[i-1]-s[i-2]) + s[i-3]
			}
		case 4:
			for i := 4; i < len(s); i++ {
				s[i] += 4*(s[i-1]+s[i-3]) - 6*s[i-2] - s[i-4]
			}
		}
	case kind >= 32:
		n := kind - 31
		if n > len(s) {
			return false
		}
		for i := range n {
			s[i] = r.signed(depth)
		}
		precision := int(r.bits(4)) + 1
		shift := int(r.signed(5))
		if precision == 16 || shift < 0 {
			return false
		}
		var k [32]int64
		for i := n - 1; i >= 0; i-- { // the last sample's first
			k[i] = r.signed(precision)
		}
		if !r.residual(s, n) {
			return false
		}
		for i := n; i < len(s); i++ {
			sum := int64(0)
			for j, v := range s[i-n : i] {
				sum += v * k[j]
			}
			s[i] += sum >> shift
		}
	default:
		return false
	}
	if wasted > 0 {
		for i := range s {
			s[i] <<= wasted
		}
	}
	return !r.over()
}

// residual reads what the prediction of s, but for its first n, is off by
// (9.2.7).
func (r *reader) residual(s []int64, n int) bool {
	method, order := r.bits(2), int(r.bits(4))
	if method > 1 || len(s)>>order<<order != len(s) || len(s)>>order < n {
		return false
	}
	wide := 4 + int(method)
	for part := range 1 << order {
		to := s[len(s)>>order*part:][:len(s)>>order]
		if part == 0 {
			to = to[n:]
		}
		k := int(r.bits(wide))
		if k == 1<<wide-1 { // not coded
			k = int(r.bits(5))
			for i := range to {
				to[i] = r.signed(k)
			}
		} else {
			for i := range to {
				v := uint64(r.zeros())<<k | r.bits(k)
				to[i] = int64(v>>1) ^ -int64(v&1)
			}
		}
		if r.over() {
			return false
		}
	}
	return true
}

// reader reads bits. After the end there are ones: they end each count of
// zeros.
type reader struct {
	b    []byte
	at   int
	v    uint64 // the next bits, from the top
	have int
}

func (r *reader) fill() {
	for r.have <= 56 {
		c := byte(0xff)
		if r.at < len(r.b) {
			c = r.b[r.at]
		}
		r.at++
		r.v |= uint64(c) << (56 - r.have)
		r.have += 8
	}
}

func (r *reader) over() bool { return r.at*8-r.have > len(r.b)*8 }

// bits reads up to 57 bits.
func (r *reader) bits(n int) uint64 {
	if r.have < n {
		r.fill()
	}
	v := r.v >> 1 >> (63 - n)
	r.v <<= n
	r.have -= n
	return v
}

func (r *reader) signed(n int) int64 {
	return int64(r.bits(n)<<(64-n)) >> (64 - n)
}

// zeros counts the bits before the next one, and reads that too.
func (r *reader) zeros() int {
	n := 0
	for {
		if r.have < 32 {
			r.fill()
		}
		if z := bits.LeadingZeros64(r.v); z < r.have {
			r.v <<= z + 1
			r.have -= z + 1
			return n + z
		}
		n += r.have
		r.v, r.have = 0, 0
	}
}
