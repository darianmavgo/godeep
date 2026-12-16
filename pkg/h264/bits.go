package h264

import "errors"

var errShort = errors.New("h264: the data ends too early")

// bits reads a NAL unit's payload, most significant bit first. Reading past
// the end gives zeros and sets over.
type bits struct {
	b    []byte
	pos  int // in bits
	over bool
}

func (r *bits) bit() uint32 {
	if r.pos>>3 >= len(r.b) {
		r.over = true
		return 0
	}
	v := r.b[r.pos>>3] >> (7 - r.pos&7) & 1
	r.pos++
	return uint32(v)
}

func (r *bits) flag() bool { return r.bit() != 0 }

func (r *bits) u(n int) uint32 {
	v := uint32(0)
	for ; n > 0; n-- {
		v = v<<1 | r.bit()
	}
	return v
}

// ue is an Exp-Golomb number (9.1).
func (r *bits) ue() uint32 {
	n := 0
	for r.bit() == 0 {
		if n++; n > 31 || r.over {
			r.over = true
			return 0
		}
	}
	return 1<<n - 1 + r.u(n)
}

func (r *bits) se() int32 {
	v := r.ue()
	if v&1 != 0 {
		return int32(v/2 + 1)
	}
	return -int32(v / 2)
}

// more is more_rbsp_data: whether anything precedes the stop bit.
func (r *bits) more() bool {
	end := len(r.b) - 1
	for end >= 0 && r.b[end] == 0 {
		end--
	}
	if end < 0 {
		return false
	}
	stop := end*8 + 7
	for b := r.b[end]; b&1 == 0; b >>= 1 {
		stop--
	}
	return r.pos < stop
}

// split cuts an Annex B byte stream into NAL units, without start codes and
// trailing zeros.
func split(b []byte) [][]byte {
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

// unescape removes the emulation prevention bytes.
func unescape(nal []byte) []byte {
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

// rawOffset is where byte n of unescape(nal) sits in nal.
func rawOffset(nal []byte, n int) int {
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
