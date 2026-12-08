package iomfb

import (
	"bytes"
	"image"
	"testing"
)

// Words from Linux's boot trace on this Mac
// (testdata/linuxref/20261202-215842-boot/rtkit/dcp.boot.trace).
func TestWordsFromLinuxTrace(t *testing.T) {
	if w := Decode(0x0000fbe000000040); w.Type != TypeSetShmem {
		t.Fatalf("set_shmem decodes as %v", w)
	}
	if got, want := SetShmem(0xfbe00000), uint64(0x0000fbe000000040); got != want {
		t.Fatalf("SetShmem = %#x, want %#x", got, want)
	}
	if got := Ack(CtxCB); got != 0x42 {
		t.Fatalf("Ack(cb) = %#x, want 0x42 (the trace's acks)", got)
	}
	m := Msg(CtxCmd, 0x1c, 0x40)
	w := Decode(m)
	if w.Type != TypeMsg || w.Ctx != CtxCmd || w.Ack || w.Offset != 0x40 || w.Length != 0x1c {
		t.Fatalf("round trip: %+v", w)
	}
}

func TestHeaderAndTags(t *testing.T) {
	b := make([]byte, 12)
	PutHeader(b, "A401", 0, 4)
	if string(b[:4]) != "104A" {
		t.Fatalf("tag stored as %q, want reversed", b[:4])
	}
	tag, in, out := Header(b)
	if tag != "A401" || in != 0 || out != 4 {
		t.Fatalf("Header = %q %d %d", tag, in, out)
	}
	// Firmware writes "D120" the same way: bytes '0' '2' '1' 'D'.
	tag, _, _ = Header([]byte("021D\x00\x00\x00\x00\x00\x00\x00\x00"))
	if id := CallbackID(tag); id != 120 {
		t.Fatalf("CallbackID(%q) = %d", tag, id)
	}
	for _, bad := range []string{"A401", "Dx20", "D12", ""} {
		if CallbackID(bad) != -1 {
			t.Fatalf("CallbackID(%q) accepted", bad)
		}
	}
}

func TestOffsets(t *testing.T) {
	for _, c := range []struct {
		ctx    Context
		rx, tx int
		txOK   bool
	}{{CtxCB, 0x60000, 0, true}, {CtxCmd, 0, 0, true}, {CtxAsync, 0x40000, 0, false}, {CtxOOBCB, 0x68000, 0x8000, true}, {CtxOOBAsync, 0x48000, 0, false}} {
		rx, _ := RxOffset(c.ctx)
		tx, ok := TxOffset(c.ctx)
		if rx != c.rx || ok != c.txOK || (ok && tx != c.tx) {
			t.Errorf("%s: rx %#x tx %#x/%v", c.ctx, rx, tx, ok)
		}
	}
	if align(13) != 0x40 || align(0x40) != 0x40 || align(0x41) != 0x80 {
		t.Fatal("align")
	}
}

// The swap request's size and field offsets, from the field sizes of
// Asahi's 13.x structs (worked out by hand in swap.go).
func TestSwapLayout(t *testing.T) {
	// dcp_swap: 10 u64, swap_id, 4 ids, 4 rects, 4+4 u32, 4 rects, 3 u32,
	// 0x30, 4 u32, 4 rects, 0x138, u32, 0x14, u32, 3, u64, u32, u8, 0x2d,
	// 0x13f, 2 u32.
	sw := 10*8 + 4 + 16 + 64 + 16 + 16 + 64 + 12 + 0x30 + 16 + 64 + 0x138 + 4 + 0x14 + 4 + 3 + 8 + 4 + 1 + 0x2d + 0x13f + 8
	if sw != swapSize {
		t.Fatalf("dcp_swap %#x, const %#x", sw, swapSize)
	}
	pi := 6*4 + 2 + 1 + 1 + 0xd + 1 + 0x26
	ci := 10*4 + 3 + 4 + 4 + 1
	base := 3 + 4*4 + 2 + 4 + 2 + 1 + 1 + 4*4 + 8 + 4 + 3*8 + 8 + 3*pi + 8 + 3*ci + 8 + 4 + 4
	if pi != planeInfoSize || base != surfaceBase {
		t.Fatalf("plane info %d (const %d), surface %d (const %d)", pi, planeInfoSize, base, surfaceBase)
	}
	req := sw + 4*surfaceSize + 4*8 + 4*8 + 5*surfaceSize + 5*8 + 1 + 8 + 8 + 1 + 4 + 4 + 1 + 4 + 5 + 1 + 1 + 1 + 1
	if req != SwapSubmitReqSize {
		t.Fatalf("swap_submit_req %d, const %d", req, SwapSubmitReqSize)
	}
	if 12+SwapSubmitReqSize+swapSubmitRespSize > 0x8000 {
		t.Fatal("a swap doesn't fit the command area")
	}
}

func TestSwapSubmitReq(t *testing.T) {
	r := image.Rect(0, 0, 3456, 74)
	b := SwapSubmitReq(Swap{ID: 7, Surfaces: [4]*Surface{1: {ID: 2, IOVA: 0x2000_4000, Format: FormatBGRA, Width: 3456, Height: 74, Stride: 3456 * 4, Src: r, Dst: r, Opaque: true}}})
	if len(b) != SwapSubmitReqSize {
		t.Fatal(len(b))
	}
	if le.Uint32(b[swSwapID:]) != 7 || le.Uint32(b[swSwapEnabled:]) != 2 || le.Uint32(b[swSwapCompleted:]) != 2 {
		t.Fatalf("id/enabled: %d %#x", le.Uint32(b[swSwapID:]), le.Uint32(b[swSwapEnabled:]))
	}
	if b[ssSurfNull] != 1 || b[ssSurfNull+1] != 0 || b[ssSurfNull+2] != 1 {
		t.Fatal("surf_null")
	}
	if le.Uint64(b[ssSurfIOVA+8:]) != 0x2000_4000 {
		t.Fatal("iova")
	}
	if le.Uint32(b[swDstRect+rectSize+8:]) != 3456 || le.Uint32(b[swDstRect+rectSize+12:]) != 74 {
		t.Fatal("dst rect")
	}
	s := b[ssSurf+surfaceSize:]
	if le.Uint32(s[sfFormat:]) != FormatBGRA || le.Uint32(s[sfStride:]) != 3456*4 || le.Uint32(s[sfBufSize:]) != 3456*4*74 {
		t.Fatal("surface")
	}
	if !bytes.Equal(b[ssSurf+surfaceSize-4:ssSurf+surfaceSize], []byte{0, 0, 0, 0}) {
		t.Fatal("surface 0 should be empty")
	}
	if string(le.AppendUint32(nil, FormatBGRA)) != "ARGB" || string(le.AppendUint32(nil, FormatL10R)) != "r01l" {
		t.Fatal("fourcc byte order")
	}
	bg := SwapSubmitReq(Swap{Background: true, BgColor: 0xff000000, Clear: 0x7})
	if le.Uint32(bg[swSwapEnabled:]) != SetBackground|0x7 || le.Uint32(bg[swBgColor:]) != 0xff000000 {
		t.Fatal("background")
	}
}

// enc builds a serialized dictionary for the parser tests.
type enc struct{ b []byte }

func (e *enc) tag(typ, size uint32, last bool) {
	for len(e.b)%4 != 0 {
		e.b = append(e.b, 0)
	}
	v := size | typ<<24
	if last {
		v |= 1 << 31
	}
	e.b = le.AppendUint32(e.b, v)
}
func (e *enc) str(s string) { e.tag(dtString, uint32(len(s)), false); e.b = append(e.b, s...) }
func (e *enc) i64(v int64)  { e.tag(dtInt64, 0, false); e.b = le.AppendUint64(e.b, uint64(v)) }
func (e *enc) boolean(v bool) {
	var n uint32
	if v {
		n = 1
	}
	e.tag(dtBool, n, false)
}
func (e *enc) dict(n int)  { e.tag(dtDict, uint32(n), false) }
func (e *enc) array(n int) { e.tag(dtArray, uint32(n), false) }

func timing(e *enc, id, w, h, hz, score int64, preferred bool, colors [][3]int64) {
	e.dict(6)
	e.str("ID")
	e.i64(id)
	e.str("IsPreferred")
	e.boolean(preferred)
	e.str("Score")
	e.i64(score)
	e.str("HorizontalAttributes")
	e.dict(1)
	e.str("Active")
	e.i64(w)
	e.str("VerticalAttributes")
	e.dict(2)
	e.str("Active")
	e.i64(h)
	e.str("PreciseSyncRate")
	e.i64(hz << 16)
	e.str("ColorModes")
	e.array(len(colors))
	for _, c := range colors { // id, score, depth; SDR RGB, not virtual
		e.dict(6)
		e.str("ID")
		e.i64(c[0])
		e.str("Score")
		e.i64(c[1])
		e.str("Depth")
		e.i64(c[2])
		e.str("EOTF")
		e.i64(0)
		e.str("PixelEncoding")
		e.i64(0)
		e.str("IsVirtual")
		e.boolean(false)
	}
}

func TestModes(t *testing.T) {
	e := &enc{b: le.AppendUint32(nil, dictHeader)}
	e.array(3)
	timing(e, 10, 3456, 2234, 60, 100, false, [][3]int64{{1, 5, 8}, {2, 9, 10}, {3, 99, 12}})
	timing(e, 11, 3456, 2234, 120, 50, true, [][3]int64{{4, 1, 10}})
	timing(e, 12, 1, 1, 60, 1000, false, nil) // no color mode: skipped
	v, err := ParseDict(e.b)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := Modes(v)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 {
		t.Fatalf("%d modes: %v", len(ms), ms)
	}
	if ms[0].TimingID != 11 || !ms[0].Preferred || ms[0].Hz != 120 || ms[0].ColorID != 4 {
		t.Fatalf("first %v", ms[0])
	}
	// 12-bit color 3 scores best overall, but SDR RGB <= 10 bits wins.
	if ms[1].TimingID != 10 || ms[1].ColorID != 2 || ms[1].Width != 3456 || ms[1].Height != 2234 {
		t.Fatalf("second %v", ms[1])
	}
}

func TestParseDictRejects(t *testing.T) {
	for name, b := range map[string][]byte{
		"empty":     nil,
		"header":    le.AppendUint32(nil, 0xd4),
		"truncated": append(le.AppendUint32(nil, dictHeader), le.AppendUint32(nil, dtInt64<<24)...),
		"padding":   append(le.AppendUint32(nil, dictHeader), le.AppendUint32(nil, dtBool<<24|1<<29)...),
		"huge":      append(le.AppendUint32(nil, dictHeader), le.AppendUint32(nil, dtArray<<24|0xffffff)...),
		"type":      append(le.AppendUint32(nil, dictHeader), le.AppendUint32(nil, 7<<24)...),
	} {
		if _, err := ParseDict(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func FuzzParseDict(f *testing.F) {
	e := &enc{b: le.AppendUint32(nil, dictHeader)}
	e.array(1)
	timing(e, 1, 2, 3, 60, 1, true, [][3]int64{{1, 1, 8}})
	f.Add(e.b)
	f.Fuzz(func(t *testing.T, b []byte) {
		v, err := ParseDict(b)
		if err == nil {
			Modes(v)
		}
	})
}

func TestCallbackParsers(t *testing.T) {
	in := make([]byte, 16)
	copy(in, "PSID") // stored reversed
	le.PutUint32(in[4:], 3)
	r, ok := ParseMapReg(in)
	if !ok || r.Obj != "DISP" || r.Index != 3 {
		t.Fatalf("%+v", r)
	}
	out := make([]byte, 28)
	PutMapReg(out, 1, 2, 3, 4)
	if le.Uint64(out) != 1 || le.Uint64(out[16:]) != 3 || le.Uint32(out[24:]) != 4 {
		t.Fatal("map_reg out")
	}
	p := make([]byte, 0x50)
	copy(p, "SUMP")
	copy(p[4:], "Temperature")
	pr, ok := ParseProp(p)
	if !ok || pr.Obj != "PMUS" || pr.Key != "Temperature" {
		t.Fatalf("%+v", pr)
	}
	chunk := make([]byte, 0x1008)
	le.PutUint32(chunk[0x1000:], 0x20)
	le.PutUint32(chunk[0x1004:], 0x10)
	d, off, ok := PropChunk(chunk)
	if !ok || off != 0x20 || len(d) != 0x10 {
		t.Fatal("chunk")
	}
	le.PutUint32(chunk[0x1004:], 0x1001)
	if _, _, ok := PropChunk(chunk); ok {
		t.Fatal("oversized chunk accepted")
	}
}
