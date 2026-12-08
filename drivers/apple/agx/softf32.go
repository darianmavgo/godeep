package agx

import (
	"math"
	"math/bits"
)

// sf is a float computed the way macOS computes InitData's power values,
// so they match the firmware's calibration blobs bit for bit. It is a port
// of drm/asahi's soft float (drivers/gpu/drm/asahi/float.rs, "GPL-2.0-only
// OR MIT", used here under MIT), which "gives bit-identical results to
// macOS in the vast majority of cases". It is not IEEE 754: it truncates
// in add, mul and div and rounds the result half up, where the CPU rounds
// half to even. 1 - 1/3 is such a case: IEEE gives 0x3f2aaaaa, this
// 0x3f2aaaab. Hardware float32 arithmetic in InitData made HwDataA differ
// from m1n1's blob (12-08 boot: at gpu_se_filter_1_a_neg).
type sf uint32

// sfOf is v's bits (a constant: Asahi's f32! macro).
func sfOf(v float32) sf { return sf(math.Float32bits(v)) }

// sfInt converts an integer (Asahi's From<u32>/From<i64>).
func sfInt(v int64) sf { return sfFromI64(v).pack() }

func (a sf) f32() float32 { return math.Float32frombits(uint32(a)) }
func (a sf) neg() sf      { return a ^ 1<<31 }
func (a sf) add(b sf) sf  { return a.unpack().add(b.unpack()).pack() }
func (a sf) sub(b sf) sf  { return a.unpack().add(b.neg().unpack()).pack() }
func (a sf) mul(b sf) sf  { return a.unpack().mul(b.unpack()).pack() }
func (a sf) div(b sf) sf  { return a.unpack().div(b.unpack()).pack() }
func (a sf) recip() sf    { return sfOf(1).div(a) } // 1 / a
func (a sf) oneMinus() sf { return sfOf(1).sub(a) } // 1 - a
func sfDivInt(n int64) sf { return sfInt(n).recip() }

// sfu is an unpacked float: value = frac * 2^(exp-31), frac normalized so
// its top set bit is bit 31 (Asahi: F32U).
type sfu struct {
	sign bool
	exp  int32
	frac int64
}

func (a sf) unpack() sfu {
	return sfu{
		sign: a&(1<<31) != 0,
		exp:  int32((uint32(a)>>23)&0xff) - 127,
		frac: int64((uint32(a)&0x7fffff)|0x800000) << 9,
	}.norm()
}

func sfFromI64(v int64) sfu {
	f := v
	if f < 0 {
		f = -f
	}
	return sfu{sign: v < 0, exp: 32, frac: f}.norm()
}

func (u *sfu) shr(shift int32) {
	if shift > 63 {
		u.exp, u.frac = 0, 0
	} else {
		u.frac >>= shift
	}
}

func align(a, b *sfu) {
	if a.exp > b.exp {
		b.shr(a.exp - b.exp)
		b.exp = a.exp
	} else {
		a.shr(b.exp - a.exp)
		a.exp = b.exp
	}
}

func (a sfu) mul(b sfu) sfu {
	return sfu{sign: a.sign != b.sign, exp: a.exp + b.exp, frac: ((a.frac >> 8) * (b.frac >> 8)) >> 16}
}

var (
	sfuInf    = sfOf(float32(math.Inf(1))).unpack()
	sfuNegInf = sfOf(float32(math.Inf(-1))).unpack()
)

func (a sfu) div(b sfu) sfu {
	if b.frac == 0 || a.isInf() {
		if a.sign {
			return sfuNegInf
		}
		return sfuInf
	}
	return sfu{sign: a.sign != b.sign, exp: a.exp - b.exp, frac: (a.frac << 24) / (b.frac >> 8)}
}

func (a sfu) add(b sfu) sfu {
	align(&a, &b)
	if a.sign == b.sign {
		a.frac += b.frac
	} else {
		a.frac -= b.frac
	}
	if a.frac < 0 {
		a.sign = !a.sign
		a.frac = -a.frac
	}
	return a
}

func (a sfu) norm() sfu {
	lz := int32(bits.LeadingZeros64(uint64(a.frac)))
	if lz > 31 {
		a.frac <<= lz - 31
		a.exp -= lz - 31
	} else if lz < 31 {
		a.frac >>= 31 - lz
		a.exp += 31 - lz
	}
	if a.isZero() {
		return sfu{sign: a.sign}
	}
	return a
}

func (a sfu) isZero() bool { return a.frac == 0 || a.exp < -126 }
func (a sfu) isInf() bool  { return a.exp > 127 }

func (a sfu) pack() sf {
	a = a.norm()
	if !a.isZero() {
		a.frac += 0x100
		a = a.norm()
	}
	var sign sf
	if a.sign {
		sign = 1 << 31
	}
	switch {
	case a.isInf():
		return sign | 0x7f800000
	case a.isZero():
		return sign
	}
	return sign | sf(uint32(a.exp+127))<<23 | sf((a.frac>>9)&0x7fffff)
}
