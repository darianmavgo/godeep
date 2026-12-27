package ave

import (
	"errors"
	"fmt"
	"math"
	"math/big"
)

// Codec selects the hardware video compression standard.
type Codec int

const (
	CodecH264 Codec = 0
	CodecHEVC Codec = 1
)

// Profile is the codec profile. For H.264 it is profile_idc (Baseline=66,
// Main=77, High=100). For HEVC it is the profile number (ProfileHEVCMain=1).
type Profile int

const (
	ProfileHEVCMain Profile = 1
	Baseline        Profile = 66
	Main            Profile = 77
	High            Profile = 100
)

// Params describe one video. The zero Codec is CodecH264, the zero Profile is
// Main (or ProfileHEVCMain for HEVC), the zero GOP 120 frames, the zero
// Quality DefaultQuality.
type Params struct {
	Width, Height  int // Width a multiple of 64, Height even
	FPSNum, FPSDen int // frames a second: FPSNum / FPSDen
	GOP            int // frames from one key frame to the next; 1: key frames only
	Quality        int // 1 to 100; constant QP when BitRate == 0, initial QP otherwise
	Profile        Profile
	// BitRate enables the 6070.11.1 firmware's native hardware rate control
	// (Start 0xff50 = 1, target rate in bits/s at 0xff30). 0 uses constant QP.
	BitRate int
	// Thrifty makes P pictures cheap. Without it the firmware spends most of
	// a P picture on random motion vectors, 30 Mbit/s at 1080p whatever the
	// QP (Linux's driver too). On a camera film at quality 60 it took a fifth
	// of the bits for 0.3 dB less (2026-12-17, TestEncoderTune).
	Thrifty bool
	Codec   Codec
	MinQP   int // optional lower QP bound when BitRate > 0 (0 defaults to 0)
	MaxQP   int // optional upper QP bound when BitRate > 0 (0 defaults to 51)
}

const (
	DefaultQuality = 60
	defaultGOP     = 120

	// The encoder reads rows one picture width apart whatever stride it is
	// told, and Linux tells it multiples of 64 (a 656 pixel wide video comes
	// out skewed there).
	widthStep   = 64
	pageSize    = 0x4000
	refSlots    = 2 // reconstructed pictures: one written, one referred to
	frameSlots  = 3 // pictures the firmware holds at once
	lowresSets      = 4
	workSets        = 4
	entropyPair     = 2
	hevcEntropySets = 2
)

// params is Params with everything the firmware's commands derive from them.
type params struct {
	codec          Codec
	w, h, cw, ch   int
	fpsNum, fpsDen uint64
	gop, refs, qp  int
	minQP, maxQP   int
	bitRate        int
	profile        Profile
	levelIDC       int
	codedCap       int
	thrifty        bool
}

// qualityQP is the QP macOS's VideoToolbox uses for quality index/100
// (omacom/linux-aurora, ave-sess.c).
var qualityQP = [101]uint8{
	48, 48, 48, 48, 48, 48, 48, 48, 48, 48, 48, 47, 47, 47, 46, 46, 46, 45, 45, 44,
	44, 44, 43, 43, 43, 42, 42, 42, 41, 41, 40, 40, 40, 39, 39, 39, 38, 38, 37, 37,
	37, 36, 36, 35, 35, 35, 34, 34, 33, 33, 33, 32, 32, 31, 31, 30, 30, 29, 29, 29,
	28, 28, 27, 27, 26, 26, 25, 25, 24, 24, 23, 23, 22, 22, 21, 21, 20, 20, 19, 18,
	18, 17, 17, 16, 15, 15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1,
	0,
}

// levels are H.264's table A-1 from level 2.1, the lowest that allows the
// 4 Mbit/s Linux's driver assumes: level_idc, macroblocks a frame and a second.
var levels = []struct{ idc, frame, rate int }{
	{21, 792, 19800}, {22, 1620, 20250}, {30, 1620, 40500}, {31, 3600, 108000}, {32, 5120, 216000},
	{40, 8192, 245760}, {41, 8192, 245760}, {42, 8704, 522240}, {50, 22080, 589824}, {51, 36864, 983040},
	{52, 36864, 2073600},
}

// HEVC Table A-8 (Main tier): level_idc (30 * level), max luma samples a
// frame and a second.
var hevcLevels = []struct{ idc, frame, rate int }{
	{30, 36864, 552960},
	{60, 122880, 3686400},
	{63, 245760, 7372800},
	{90, 552960, 16588800},
	{93, 983040, 33177600},
	{120, 2228224, 66846720},
	{123, 2228224, 133693440},
	{150, 8912896, 267386880},
	{153, 8912896, 534773760},
}

func alignUp(v, a int) int { return (v + a - 1) / a * a }
func divUp(v, a int) int   { return (v + a - 1) / a }

func pow2(v int) int {
	p := 1
	for p < v {
		p <<= 1
	}
	return p
}

func (in Params) resolve() (params, error) {
	if in.Profile == 0 {
		if in.Codec == CodecHEVC {
			in.Profile = ProfileHEVCMain
		} else {
			in.Profile = Main
		}
	}
	if in.GOP == 0 {
		in.GOP = defaultGOP
	}
	if in.Quality == 0 {
		in.Quality = DefaultQuality
	}
	maxQP := in.MaxQP
	if maxQP == 0 {
		maxQP = 51
	}
	switch {
	case in.Codec != CodecH264 && in.Codec != CodecHEVC:
		return params{}, fmt.Errorf("ave: unknown codec %d", in.Codec)
	case in.Width < 64 || in.Width > 4096 || in.Width%widthStep != 0 || in.Height < 64 || in.Height > 4096 || in.Height%2 != 0:
		return params{}, fmt.Errorf("ave: can't encode %dx%d: the width must be a multiple of 64, the height even, both 64 to 4096", in.Width, in.Height)
	case in.FPSNum <= 0 || in.FPSDen <= 0 || in.FPSNum/in.FPSDen > 1000:
		return params{}, fmt.Errorf("ave: bad frame rate %d/%d", in.FPSNum, in.FPSDen)
	case in.GOP < 1 || in.Quality < 1 || in.Quality > 100 || in.BitRate < 0:
		return params{}, fmt.Errorf("ave: bad key frame distance %d, quality %d or bit rate %d", in.GOP, in.Quality, in.BitRate)
	case in.MinQP < 0 || maxQP > 51 || in.MinQP > maxQP:
		return params{}, fmt.Errorf("ave: bad QP range %d..%d", in.MinQP, maxQP)
	case in.Codec == CodecH264 && in.Profile != Baseline && in.Profile != Main && in.Profile != High:
		return params{}, fmt.Errorf("ave: unknown H.264 profile %d", in.Profile)
	case in.Codec == CodecHEVC && in.Profile != ProfileHEVCMain:
		return params{}, fmt.Errorf("ave: unsupported HEVC profile %d (want ProfileHEVCMain)", in.Profile)
	}
	ch := alignUp(in.Height, 16)
	if in.Codec == CodecHEVC {
		ch = alignUp(in.Height, 8)
	}
	p := params{codec: in.Codec, w: in.Width, h: in.Height, cw: in.Width, ch: ch,
		fpsNum: uint64(in.FPSNum), fpsDen: uint64(in.FPSDen), gop: in.GOP, refs: refSlots,
		qp: int(qualityQP[in.Quality]), minQP: in.MinQP, maxQP: maxQP, bitRate: in.BitRate,
		profile: in.Profile, thrifty: in.Thrifty}
	if p.gop == 1 {
		p.refs = 1
	}
	// Twice the picture: constant quality has no other bound.
	p.codedCap = max(alignUp(2*alignUp(3*p.cw*p.ch/2, pageSize), pageSize), 0x3c000)
	if p.codec == CodecHEVC {
		samples := p.cw * p.ch
		side := max(p.cw, p.ch)
		for _, l := range hevcLevels {
			if samples <= l.frame && side*side <= 8*l.frame && uint64(samples)*p.fpsNum <= uint64(l.rate)*p.fpsDen {
				p.levelIDC = l.idc
				return p, nil
			}
		}
		return params{}, errors.New("ave: no HEVC level allows this size at this rate")
	}
	mbs := p.cw * p.ch / 256
	side := max(p.cw, p.ch) / 16
	for _, l := range levels {
		if mbs <= l.frame && side*side <= 8*l.frame && uint64(mbs)*p.fpsNum <= uint64(l.rate)*p.fpsDen {
			p.levelIDC = l.idc
			return p, nil
		}
	}
	return params{}, errors.New("ave: no H.264 level allows this size at this rate")
}

func (p *params) fpsInt() uint32 {
	return uint32(max((p.fpsNum+p.fpsDen/2)/p.fpsDen, 1))
}

// double is num/den as the firmware's double, rounded down as Linux does.
func double(num, den uint64) uint64 {
	q := new(big.Float).SetPrec(53).SetMode(big.ToZero)
	q.Quo(new(big.Float).SetUint64(num), new(big.Float).SetUint64(den))
	f, _ := q.Float64()
	return math.Float64bits(f)
}

// recon is where the parts of a reconstructed picture lie: compressed luma
// and chroma tiles, then the two tables that describe them.
type recon struct{ luma, chroma, lumaMeta, chromaMeta, size int }

func (p *params) recon() recon {
	lc, lr := divUp(p.cw, 32), divUp(p.ch+4, 32)
	cc, cr := divUp(p.cw/2, 16), divUp(p.ch/2+4, 16)
	r := recon{chroma: 1024 * lc * lr}
	r.lumaMeta = alignUp(r.chroma+alignUp(512*cc*cr, 128), 128)
	lm := alignUp(32*pow2(lc)*pow2(lr), 128)
	r.chromaMeta = r.lumaMeta + lm
	r.size = r.lumaMeta + alignUp(lm+alignUp(8*pow2(cc)*pow2(cr), 128), 128)
	return r
}

// Sizes of the firmware's working buffers (ave-sizes.h, H.264).
func (p *params) colocatedSize() int { return alignUp(8*p.w, 128) * divUp(p.h, 16) }
func (p *params) lowresSize() int    { return alignUp(p.w, 64) * (p.ch/4 + 12) }
func (p *params) searchSize() int    { return alignUp(4*p.w, 128)*divUp(p.h, 64) + 1024 }
func (p *params) rowInfoSize() int {
	if p.codec == CodecHEVC {
		rows := divUp(divUp(p.h, 32), 2)
		raw := 192 * divUp(p.w, 32) * max(rows-1, 0)
		return alignUp(max(raw, pageSize), pageSize)
	}
	return alignUp(16*p.w, pageSize)
}
func (p *params) rowPixelSize() int {
	if p.codec == CodecHEVC {
		rows := divUp(divUp(p.h, 32), 2)
		raw := 768 * divUp(p.w, 32) * max(rows-1, 0)
		return alignUp(max(raw, pageSize), pageSize)
	}
	return alignUp(alignUp(64*p.w, 1024), pageSize)
}
func (p *params) rowDataSize() int { return alignUp(56*divUp(p.w, 16), pageSize) }
func (p *params) rowFWSize() int   { return alignUp(4*p.w, pageSize) }
func (p *params) entropySize() int {
	if p.codec == CodecHEVC {
		return alignUp(2304*divUp(p.w, 32)*divUp(p.h, 64), pageSize)
	}
	return alignUp(64*p.w, 1024) * max(8, divUp(p.h, 64))
}
func (p *params) statsSize() int {
	sz := alignUp(82*p.cw*p.ch/256, pageSize)
	if p.codec == CodecHEVC {
		return max(sz, hevcShdrEntries*hevcShdrStride)
	}
	return sz
}
func (p *params) pictureSize() int        { return p.w * alignUp(p.h, 16) * 3 / 2 }
func (p *params) hevcExtraSize() int      { return alignUp(alignUp(p.w, 32)*divUp(p.h, 32), pageSize) }
func (p *params) hevcTranscodedSize() int { return alignUp((p.codedCap+1)/2, pageSize) }
