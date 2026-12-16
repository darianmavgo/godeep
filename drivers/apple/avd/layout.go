package avd

import "math/bits"

func up(x, a int) int { return (x + a - 1) / a * a }

// layout is how a picture lies in its buffer: NV12 (or P010) as programs
// want it, then the compressed copy later pictures are predicted from, then
// the motion vectors.
type layout struct {
	stride, uv       int // luma at 0
	comp             int
	comps            [4]uint32 // luma's headers, luma, chroma's headers, chroma
	mv, size, height int
}

// pow2 is the next power of two.
func pow2(x int) int { return 1 << bits.Len(uint(x-1)) }

// newLayout leaves mv bytes for motion vectors.
func newLayout(w, h, depth, mv int) layout {
	w, h = up(w, 64), up(h, 16)
	bytes := 1
	if depth > 8 {
		bytes = 2
	}
	l := layout{stride: w * bytes, height: h}
	l.uv = l.stride * h
	l.comp = l.uv * 3 / 2
	// tiles of 32x32 luma samples with 32 bytes of header each, and of
	// 16x16 chroma pairs with 8
	tiles := func(w, h, dim, sample, hdr int) (data, meta int) {
		x, y := up(w, dim)/dim, up(h, dim)/dim
		return x * y * dim * dim * sample, up(pow2(x)*pow2(y)*hdr, 16)
	}
	y, ym := tiles(w, h, 32, bytes, 32)
	uvBytes := 2
	if depth > 8 {
		uvBytes = 3 // 20 bits
	}
	c, cm := tiles(w/2, h/2, 16, uvBytes, 8)
	l.comps = [4]uint32{uint32(y), 0, uint32(y + ym + c), uint32(y + ym)}
	l.mv = up(l.comp+y+ym+c+cm, 256)
	l.size = l.mv + mv
	return l
}

// What the motion vectors of a picture take.
func h264Motion(w, h int) int { return (up(w, 64)/16 + 1) * (up(h, 16)/16 + 1) * 64 }
func hevcMotion(w, h int) int { return up(w, 64) / 64 * (up(h, 64) / 64) * 256 }
