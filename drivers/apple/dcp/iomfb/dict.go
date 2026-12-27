package iomfb

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// The firmware's serialized dictionaries (TimingElements, DisplayAttributes,
// ...), sent in chunks by prop_start/prop_chunk/prop_end. Format (Asahi
// parser.c): a u32 header 0xd3, then values, each a 4-byte-aligned u32 tag
// (size in bits 23:0, type in 28:24, two bits that must be zero, "last" in
// bit 31) and a payload: dictionaries hold size key/value pairs, arrays
// size values, int64s 8 bytes, strings and blobs size bytes, bools none
// (the value is the size).

const dictHeader = 0xd3

const (
	dtDict   = 1
	dtArray  = 2
	dtInt64  = 4
	dtString = 9
	dtBlob   = 10
	dtBool   = 11
)

// Value is one decoded value: map[string]Value, []Value, int64, string,
// []byte or bool.
type Value any

// maxDepth bounds nesting so a hostile blob can't exhaust the stack.
const maxDepth = 32

var errDict = errors.New("iomfb: bad dictionary")

// ParseDict decodes a serialized dictionary blob.
func ParseDict(b []byte) (Value, error) {
	if len(b) < 4 || le.Uint32(b) != dictHeader {
		return nil, fmt.Errorf("%w: header", errDict)
	}
	p := &dictParser{b: b, pos: 4}
	return p.value(0)
}

type dictParser struct {
	b   []byte
	pos int
}

func (p *dictParser) take(n int) ([]byte, error) {
	if n < 0 || p.pos+n > len(p.b) || p.pos+n < p.pos {
		return nil, fmt.Errorf("%w: %d bytes past the end at %d", errDict, n, p.pos)
	}
	s := p.b[p.pos : p.pos+n]
	p.pos += n
	return s, nil
}

func (p *dictParser) value(depth int) (Value, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("%w: nested too deep", errDict)
	}
	p.pos = (p.pos + 3) &^ 3
	t, err := p.take(4)
	if err != nil {
		return nil, err
	}
	tag := le.Uint32(t)
	size, typ := int(tag&0xffffff), tag>>24&0x1f
	if tag>>29&3 != 0 {
		return nil, fmt.Errorf("%w: padding bits in tag %#x", errDict, tag)
	}
	switch typ {
	case dtDict:
		if size > len(p.b) {
			return nil, fmt.Errorf("%w: dictionary of %d", errDict, size)
		}
		m := make(map[string]Value, size)
		for range size {
			k, err := p.value(depth + 1)
			if err != nil {
				return nil, err
			}
			ks, ok := k.(string)
			if !ok {
				return nil, fmt.Errorf("%w: key %T", errDict, k)
			}
			v, err := p.value(depth + 1)
			if err != nil {
				return nil, err
			}
			m[ks] = v
		}
		return m, nil
	case dtArray:
		if size > len(p.b) {
			return nil, fmt.Errorf("%w: array of %d", errDict, size)
		}
		a := make([]Value, 0, size)
		for range size {
			v, err := p.value(depth + 1)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		return a, nil
	case dtInt64:
		v, err := p.take(8)
		if err != nil {
			return nil, err
		}
		return int64(le.Uint64(v)), nil
	case dtString:
		v, err := p.take(size)
		if err != nil {
			return nil, err
		}
		return strings.TrimRight(string(v), "\x00"), nil
	case dtBlob:
		v, err := p.take(size)
		if err != nil {
			return nil, err
		}
		return append([]byte(nil), v...), nil
	case dtBool:
		return size != 0, nil
	}
	return nil, fmt.Errorf("%w: type %d", errDict, typ)
}

// Mode is one timing mode from TimingElements, with the color mode Linux
// would pick for it (SDR RGB up to 10 bits first).
type Mode struct {
	TimingID, ColorID int64
	HDRColorID        int64 // optional HDR/PQ color mode ID (-1 or 0 if none)
	Width, Height     int   // the whole panel, notch rows included
	Hz                float64
	RateQ16           uint32  // PreciseSyncRate in 16.16 fixed point
	MinHz, MaxHz      float64 // VRR bounds (0 if fixed timing)
	VRR               bool
	Score             int64
	Preferred         bool
	Depth             int64
}

func (m Mode) String() string {
	s := fmt.Sprintf("%dx%d@%.2f timing %d color %d (%d-bit)", m.Width, m.Height, m.Hz, m.TimingID, m.ColorID, m.Depth)
	if m.Preferred {
		s += " preferred"
	}
	return s
}

func dictInt(m map[string]Value, k string) (int64, bool) {
	v, ok := m[k].(int64)
	return v, ok
}

// Modes extracts the usable modes from a TimingElements value, best first
// (preferred, then score), as Asahi's enumerate_modes picks them: virtual
// modes and modes without a color mode are skipped.
func Modes(v Value) ([]Mode, error) {
	arr, ok := v.([]Value)
	if !ok {
		return nil, fmt.Errorf("iomfb: TimingElements is %T, not an array", v)
	}
	var out []Mode
	for _, e := range arr {
		m, ok := e.(map[string]Value)
		if !ok {
			continue
		}
		if virt, _ := m["IsVirtual"].(bool); virt {
			continue
		}
		var md Mode
		var hasID bool
		md.TimingID, hasID = dictInt(m, "ID")
		if !hasID {
			continue
		}
		md.Score, _ = dictInt(m, "Score")
		md.Preferred, _ = m["IsPreferred"].(bool)
		if h, ok := m["HorizontalAttributes"].(map[string]Value); ok {
			a, _ := dictInt(h, "Active")
			md.Width = int(a)
		}
		if vv, ok := m["VerticalAttributes"].(map[string]Value); ok {
			a, _ := dictInt(vv, "Active")
			md.Height = int(a)
			r, _ := dictInt(vv, "PreciseSyncRate")
			if r > 0 {
				md.RateQ16 = uint32(r)
				md.Hz = float64(r) / 65536
			}
			minR, _ := dictInt(vv, "MinRefreshRate")
			maxR, _ := dictInt(vv, "MaxRefreshRate")
			if low, high, ok := RefreshRange(md.RateQ16, uint32(minR), uint32(maxR), false); ok {
				md.VRR = true
				md.MinHz = float64(low) / 65536
				md.MaxHz = float64(high) / 65536
			}
		}
		cid, depth, ok := pickColor(m["ColorModes"])
		if !ok {
			continue
		}
		md.ColorID, md.Depth = cid, depth
		if hcid, ok := pickHDRColor(m["ColorModes"]); ok {
			md.HDRColorID = hcid
		}
		out = append(out, md)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Preferred != out[j].Preferred {
			return out[i].Preferred
		}
		return out[i].Score > out[j].Score
	})
	return out, nil
}

// pickColor chooses a color mode the way Asahi does: the best-scoring SDR
// RGB mode of at most 10 bits, else SDR 4:4:4, else any SDR, else any.
func pickColor(v Value) (id, depth int64, ok bool) {
	arr, _ := v.([]Value)
	type cm struct{ id, score, depth int64 }
	best := [4]cm{{-1, -1, 0}, {-1, -1, 0}, {-1, -1, 0}, {-1, -1, 0}}
	consider := func(k int, c cm) {
		if c.score > best[k].score {
			best[k] = c
		}
	}
	for _, e := range arr {
		m, ok := e.(map[string]Value)
		if !ok {
			continue
		}
		if virt, has := m["IsVirtual"].(bool); !has || virt {
			continue // Linux treats a missing IsVirtual as virtual
		}
		var c cm
		var okID, okScore bool
		c.id, okID = dictInt(m, "ID")
		c.score, okScore = dictInt(m, "Score")
		if !okID || !okScore || c.id < 0 || c.score < 0 {
			continue
		}
		c.depth, _ = dictInt(m, "Depth")
		if c.depth < 8 || c.depth > 12 {
			continue
		}
		eotf, _ := dictInt(m, "EOTF")
		enc, _ := dictInt(m, "PixelEncoding")
		if eotf == 0 { // SDR gamma
			if enc == 0 && c.depth <= 10 {
				consider(0, c)
			} else if enc == 2 && c.depth <= 10 {
				consider(1, c)
			}
			consider(2, c)
		}
		consider(3, c)
	}
	for _, c := range best {
		if c.score >= 0 {
			return c.id, c.depth, true
		}
	}
	return 0, 0, false
}

// pickHDRColor finds the best-scoring non-virtual HDR (PQ/HLG, EOTF != 0)
// color mode if the display advertises one.
func pickHDRColor(v Value) (id int64, ok bool) {
	arr, _ := v.([]Value)
	var bestID int64 = -1
	var bestScore int64 = -1
	for _, e := range arr {
		m, ok := e.(map[string]Value)
		if !ok {
			continue
		}
		if virt, has := m["IsVirtual"].(bool); !has || virt {
			continue
		}
		cid, okID := dictInt(m, "ID")
		score, okScore := dictInt(m, "Score")
		if !okID || !okScore || cid < 0 || score < 0 {
			continue
		}
		eotf, _ := dictInt(m, "EOTF")
		if eotf == 0 {
			continue
		}
		if score > bestScore {
			bestID, bestScore = cid, score
		}
	}
	return bestID, bestID >= 0
}

// Keys lists a dictionary's keys, sorted (for logs).
func Keys(v Value) []string {
	m, ok := v.(map[string]Value)
	if !ok {
		return nil
	}
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
