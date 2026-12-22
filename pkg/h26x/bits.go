// Package h26x has what H.264 and H.265 streams share: NAL units and
// their bits.
package h26x

import "errors"

// ErrShort is for a unit that ended in the middle.
var ErrShort = errors.New("the data ends too early")

// Bits reads a NAL unit's payload, most significant bit first. Reading past
// the end gives zeros and sets Over.
type Bits struct {
	B    []byte
	Pos  int // in bits
	Over bool
}

// Bit, Flag and U read one bit, one as a bool, and n.
func (r *Bits) Bit() uint32 {
	if r.Pos>>3 >= len(r.B) {
		r.Over = true
		return 0
	}
	v := r.B[r.Pos>>3] >> (7 - r.Pos&7) & 1
	r.Pos++
	return uint32(v)
}

func (r *Bits) Flag() bool { return r.Bit() != 0 }

func (r *Bits) U(n int) uint32 {
	v := uint32(0)
	for ; n > 0; n-- {
		v = v<<1 | r.Bit()
	}
	return v
}

// UE is an Exp-Golomb number (9.1).
func (r *Bits) UE() uint32 {
	n := 0
	for r.Bit() == 0 {
		if n++; n > 31 || r.Over {
			r.Over = true
			return 0
		}
	}
	return 1<<n - 1 + r.U(n)
}

// SE is a signed one.
func (r *Bits) SE() int32 {
	v := r.UE()
	if v&1 != 0 {
		return int32(v/2 + 1)
	}
	return -int32(v / 2)
}

// More is more_rbsp_data: whether anything precedes the stop bit.
func (r *Bits) More() bool {
	end := len(r.B) - 1
	for end >= 0 && r.B[end] == 0 {
		end--
	}
	if end < 0 {
		return false
	}
	stop := end*8 + 7
	for b := r.B[end]; b&1 == 0; b >>= 1 {
		stop--
	}
	return r.Pos < stop
}

// Split cuts an Annex B byte stream into NAL units, without start codes and
// trailing zeros.
func Split(b []byte) [][]byte {
	var out [][]byte
	start := -1
	add := func(end int) {
		if start < 0 {
			return
		}
		for end > start && b[end-1] == 0 {
			end--
		}
		if end > start {
			out = append(out, b[start:end])
		}
	}
	for i := 0; i+2 < len(b); {
		switch {
		case b[i+2] > 1:
			i += 3
		case b[i] == 0 && b[i+1] == 0 && b[i+2] == 1:
			add(i)
			start = i + 3
			i += 3
		default:
			i++
		}
	}
	add(len(b))
	return out
}

// Unescape removes the emulation prevention bytes.
func Unescape(nal []byte) []byte {
	out := make([]byte, 0, len(nal))
	zeros := 0
	for _, c := range nal {
		if zeros >= 2 && c == 3 {
			zeros = 0
			continue
		}
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
		out = append(out, c)
	}
	return out
}

// RawOffset is where byte n of Unescape(nal) sits in nal.
func RawOffset(nal []byte, n int) int {
	zeros, got := 0, 0
	for i, c := range nal {
		if zeros >= 2 && c == 3 {
			zeros = 0
			continue
		}
		if got == n {
			return i
		}
		got++
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return len(nal)
}

// Color says how samples become colours, as the video usability information
// of both standards has it. The zero value says nothing.
type Color struct {
	Full   bool  // the whole range of values, not 16 to 235
	Matrix uint8 // ISO/IEC 23091-2: 1 BT.709, 5 and 6 BT.601, 9 BT.2020; 0 and 2: not said
}

// VideoSignal reads the beginning the two VUIs share (H.264 E.1.1, H.265
// E.2.1), up to the colours.
func VideoSignal(r *Bits) (c Color) {
	if r.Flag() && r.U(8) == 255 { // aspect ratio
		r.U(32)
	}
	if r.Flag() { // overscan
		r.Bit()
	}
	if r.Flag() {
		r.U(3)
		c.Full = r.Flag()
		if r.Flag() {
			r.U(16)
			c.Matrix = uint8(r.U(8))
		}
	}
	return c
}
