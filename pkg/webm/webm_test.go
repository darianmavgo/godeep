package webm

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"testing"
	"time"

	"godeep/pkg/mp4"
)

// --- Minimal EBML encoder helpers for pure-logic container tests ---

func encodeID(id uint32) []byte {
	switch {
	case id <= 0xFF:
		return []byte{byte(id)}
	case id <= 0xFFFF:
		return []byte{byte(id >> 8), byte(id)}
	case id <= 0xFFFFFF:
		return []byte{byte(id >> 16), byte(id >> 8), byte(id)}
	default:
		return []byte{byte(id >> 24), byte(id >> 16), byte(id >> 8), byte(id)}
	}
}

func encodeVINT(v uint64) []byte {
	for n := 1; n <= 8; n++ {
		limit := (uint64(1) << (7 * uint(n))) - 1
		if v < limit {
			out := make([]byte, n)
			for i := n - 1; i >= 0; i-- {
				out[i] = byte(v)
				v >>= 8
			}
			out[0] |= byte(0x80 >> uint(n-1))
			return out
		}
	}
	panic("vint overflow")
}

func encodeSignedVINT(v int64) []byte {
	for n := 1; n <= 8; n++ {
		bias := int64((uint64(1) << (7*uint(n) - 1)) - 1)
		u := v + bias
		if u >= 0 && uint64(u) < (uint64(1)<<(7*uint(n)))-1 {
			out := make([]byte, n)
			val := uint64(u)
			for i := n - 1; i >= 0; i-- {
				out[i] = byte(val)
				val >>= 8
			}
			out[0] |= byte(0x80 >> uint(n-1))
			return out
		}
	}
	panic("signed vint overflow")
}

func elem(id uint32, body ...[]byte) []byte {
	var payload []byte
	for _, b := range body {
		payload = append(payload, b...)
	}
	var out []byte
	out = append(out, encodeID(id)...)
	out = append(out, encodeVINT(uint64(len(payload)))...)
	out = append(out, payload...)
	return out
}

func elemUnknown(id uint32, body ...[]byte) []byte {
	var out []byte
	out = append(out, encodeID(id)...)
	out = append(out, 0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF) // 8-byte unknown size
	for _, b := range body {
		out = append(out, b...)
	}
	return out
}

func uintBytes(v uint64) []byte {
	if v == 0 {
		return []byte{0}
	}
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], v)
	i := 0
	for i < 7 && buf[i] == 0 {
		i++
	}
	return buf[i:]
}

func float64Bytes(v float64) []byte {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], math.Float64bits(v))
	return buf[:]
}

func float32Bytes(v float32) []byte {
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], math.Float32bits(v))
	return buf[:]
}

func simpleBlock(trackNum uint64, relTS int16, flags byte, payload []byte) []byte {
	var b []byte
	b = append(b, encodeVINT(trackNum)...)
	var ts [2]byte
	binary.BigEndian.PutUint16(ts[:], uint16(relTS))
	b = append(b, ts[:]...)
	b = append(b, flags)
	b = append(b, payload...)
	return b
}

func ebmlHeader(docType string) []byte {
	return elem(idEBML, elem(idDocType, []byte(docType)))
}

func TestOpenVP9AndAACWebM(t *testing.T) {
	aacConfig := []byte{0x11, 0x90} // 48 kHz stereo AAC-LC AudioSpecificConfig
	vp9Frame0 := []byte{0x82, 0x49, 0x83, 0x42, 0x00, 0x11}
	vp9Frame1 := []byte{0x86, 0x01, 0x02, 0x03}
	vp9Frame2 := []byte{0x82, 0x49, 0x83, 0x42, 0x00, 0x22}
	aacFrame0 := []byte{0x21, 0x10, 0x04, 0x60}
	aacFrame1 := []byte{0x21, 0x10, 0x04, 0x61}

	info := elem(idInfo,
		elem(idTimestampScale, uintBytes(1_000_000)),
		elem(idDuration, float64Bytes(2500.0)), // 2.5s
	)
	tracks := elem(idTracks,
		elem(idTrackEntry,
			elem(idTrackNumber, uintBytes(1)),
			elem(idTrackType, uintBytes(trackTypeVideo)),
			elem(idDefaultDuration, uintBytes(33_333_333)),
			elem(idCodecID, []byte("V_VP9")),
			elem(idVideo,
				elem(idPixelWidth, uintBytes(1920)),
				elem(idPixelHeight, uintBytes(1080)),
			),
		),
		elem(idTrackEntry,
			elem(idTrackNumber, uintBytes(2)),
			elem(idTrackType, uintBytes(trackTypeAudio)),
			elem(idCodecID, []byte("A_AAC")),
			elem(idCodecPrivate, aacConfig),
			elem(idAudio,
				elem(idSamplingFrequency, float32Bytes(48000)),
				elem(idChannels, uintBytes(2)),
			),
		),
	)
	cluster0 := elem(idCluster,
		elem(idTimestamp, uintBytes(0)),
		elem(idSimpleBlock, simpleBlock(1, 0, 0x80, vp9Frame0)),
		elem(idSimpleBlock, simpleBlock(2, 0, 0x80, aacFrame0)),
		elem(idSimpleBlock, simpleBlock(1, 33, 0x00, vp9Frame1)),
	)
	cluster1 := elem(idCluster,
		elem(idTimestamp, uintBytes(1000)),
		elem(idSimpleBlock, simpleBlock(1, 0, 0x80, vp9Frame2)),
		elem(idSimpleBlock, simpleBlock(2, 21, 0x80, aacFrame1)),
	)
	file := append(ebmlHeader("webm"), elem(idSegment, info, tracks, cluster0, cluster1)...)

	r := bytes.NewReader(file)
	f, err := Open(r, int64(len(file)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if f.Duration != 2500*time.Millisecond {
		t.Fatalf("Duration = %v, want 2.5s", f.Duration)
	}
	if len(f.Tracks) != 2 {
		t.Fatalf("Tracks = %d, want 2", len(f.Tracks))
	}

	v := f.Tracks[0]
	if v.Kind != "vide" || v.Codec != "vp09" || v.Width != 1920 || v.Height != 1080 {
		t.Fatalf("video track = %+v", v)
	}
	if len(v.Samples) != 3 {
		t.Fatalf("video samples = %d, want 3", len(v.Samples))
	}
	wantTimes := []time.Duration{0, 33 * time.Millisecond, 1000 * time.Millisecond}
	wantKeys := []bool{true, false, true}
	wantPayloads := [][]byte{vp9Frame0, vp9Frame1, vp9Frame2}
	for i := range v.Samples {
		if v.Samples[i].Show != wantTimes[i] || v.Samples[i].Decode != wantTimes[i] {
			t.Errorf("video[%d] time = (%v, %v), want %v", i, v.Samples[i].Decode, v.Samples[i].Show, wantTimes[i])
		}
		if v.Samples[i].Key != wantKeys[i] {
			t.Errorf("video[%d] key = %v, want %v", i, v.Samples[i].Key, wantKeys[i])
		}
		got, err := v.Read(r, i, nil)
		if err != nil {
			t.Fatalf("video.Read(%d): %v", i, err)
		}
		if !bytes.Equal(got, wantPayloads[i]) {
			t.Errorf("video[%d] payload = %x, want %x", i, got, wantPayloads[i])
		}
	}
	if idx := v.Seek(500 * time.Millisecond); idx != 0 {
		t.Errorf("Seek(500ms) = %d, want 0", idx)
	}
	if idx := v.Seek(1200 * time.Millisecond); idx != 2 {
		t.Errorf("Seek(1200ms) = %d, want 2", idx)
	}

	a := f.Tracks[1]
	if a.Kind != "soun" || a.Codec != "mp4a" || a.Rate != 48000 || a.Channels != 2 {
		t.Fatalf("audio track = %+v", a)
	}
	if !bytes.Equal(a.Config, aacConfig) {
		t.Fatalf("audio config = %x, want %x", a.Config, aacConfig)
	}
	if len(a.Samples) != 2 || a.Samples[1].Show != 1021*time.Millisecond {
		t.Fatalf("audio samples = %+v", a.Samples)
	}
	gotAudio, err := a.Read(r, 1, nil)
	if err != nil || !bytes.Equal(gotAudio, aacFrame1) {
		t.Fatalf("audio.Read(1) = %x, %v", gotAudio, err)
	}
}

func TestOpenH264AndHEVCMKVWithBlockGroup(t *testing.T) {
	// Minimal valid avcC: version=1, profile=66, compat=0, level=30,
	// lengthSizeMinusOne=3 (4-byte NAL lengths), 1 SPS (3 bytes), 1 PPS (2 bytes).
	avcC := []byte{
		0x01, 0x42, 0x00, 0x1E, 0xFF,
		0xE1, 0x00, 0x03, 0x67, 0x42, 0x00,
		0x01, 0x00, 0x02, 0x68, 0xCE,
	}
	// Length-prefixed IDR NAL unit (4-byte length = 3).
	nalIDR := []byte{0x00, 0x00, 0x00, 0x03, 0x65, 0x88, 0x80}
	nalP := []byte{0x00, 0x00, 0x00, 0x02, 0x41, 0x9A}

	tracks := elem(idTracks,
		elem(idTrackEntry,
			elem(idTrackNumber, uintBytes(1)),
			elem(idTrackType, uintBytes(trackTypeVideo)),
			elem(idCodecID, []byte("V_MPEG4/ISO/AVC")),
			elem(idCodecPrivate, avcC),
			elem(idVideo,
				elem(idPixelWidth, uintBytes(1280)),
				elem(idPixelHeight, uintBytes(720)),
			),
		),
		elem(idTrackEntry,
			elem(idTrackNumber, uintBytes(2)),
			elem(idTrackType, uintBytes(trackTypeVideo)),
			elem(idCodecID, []byte("V_MPEGH/ISO/HEVC")),
			elem(idVideo,
				elem(idPixelWidth, uintBytes(3840)),
				elem(idPixelHeight, uintBytes(2160)),
			),
		),
	)

	// BlockGroup without ReferenceBlock => keyframe.
	bgKey := elem(idBlockGroup,
		elem(idBlockDuration, uintBytes(40)),
		elem(idBlock, simpleBlock(1, 0, 0x00, nalIDR)),
	)
	// BlockGroup with ReferenceBlock (placed after Block) => non-keyframe.
	bgRef := elem(idBlockGroup,
		elem(idBlock, simpleBlock(1, 40, 0x00, nalP)),
		elem(idReferenceBlock, []byte{0xD8}), // -40 in signed 1-byte big-endian
		elem(idBlockDuration, uintBytes(40)),
	)

	cluster := elem(idCluster,
		elem(idTimestamp, uintBytes(0)),
		bgKey,
		bgRef,
	)

	// Omit Info.Duration to verify fallback duration from BlockDuration.
	file := append(ebmlHeader("matroska"), elem(idSegment, tracks, cluster)...)
	r := bytes.NewReader(file)
	f, err := Open(r, int64(len(file)))
	if err != nil {
		t.Fatalf("Open MKV: %v", err)
	}
	if f.Duration != 80*time.Millisecond {
		t.Fatalf("fallback Duration = %v, want 80ms", f.Duration)
	}
	if len(f.Tracks) != 2 {
		t.Fatalf("Tracks = %d, want 2", len(f.Tracks))
	}
	if f.Tracks[0].Codec != "avc1" || f.Tracks[1].Codec != "hvc1" {
		t.Fatalf("codecs = (%s, %s), want (avc1, hvc1)", f.Tracks[0].Codec, f.Tracks[1].Codec)
	}

	avc := f.Tracks[0]
	if len(avc.Samples) != 2 || !avc.Samples[0].Key || avc.Samples[1].Key {
		t.Fatalf("BlockGroup keyframe flags wrong: %+v", avc.Samples)
	}

	// Verify CodecPrivate works directly with mp4.Track.AnnexB() and mp4.StartCodes().
	sets, lengths, err := avc.AnnexB()
	if err != nil {
		t.Fatalf("AnnexB: %v", err)
	}
	if lengths != 4 {
		t.Fatalf("NAL length size = %d, want 4", lengths)
	}
	raw, err := avc.Read(r, 0, nil)
	if err != nil {
		t.Fatalf("Read(0): %v", err)
	}
	annexB, err := mp4.StartCodes(append([]byte(nil), sets...), raw, lengths)
	if err != nil {
		t.Fatalf("StartCodes: %v", err)
	}
	want := []byte{
		0, 0, 0, 1, 0x67, 0x42, 0x00,
		0, 0, 0, 1, 0x68, 0xCE,
		0, 0, 0, 1, 0x65, 0x88, 0x80,
	}
	if !bytes.Equal(annexB, want) {
		t.Fatalf("AnnexB output = %x, want %x", annexB, want)
	}
}

func TestLacingModes(t *testing.T) {
	// 3 frames for Xiph lacing, including one >= 255 bytes (260 bytes = 255 + 5).
	x0 := bytes.Repeat([]byte{0xAA}, 260)
	x1 := []byte{0xBB, 0xBC, 0xBD}
	x2 := []byte{0xCC, 0xCD, 0xCE, 0xCF}
	var xiphPayload []byte
	xiphPayload = append(xiphPayload, 2) // 3 frames - 1
	xiphPayload = append(xiphPayload, 255, 5)
	xiphPayload = append(xiphPayload, 3)
	xiphPayload = append(xiphPayload, x0...)
	xiphPayload = append(xiphPayload, x1...)
	xiphPayload = append(xiphPayload, x2...)

	// 3 frames for Fixed-size lacing (4 bytes each).
	f0 := []byte{1, 2, 3, 4}
	f1 := []byte{5, 6, 7, 8}
	f2 := []byte{9, 10, 11, 12}
	var fixedPayload []byte
	fixedPayload = append(fixedPayload, 2) // 3 frames - 1
	fixedPayload = append(fixedPayload, f0...)
	fixedPayload = append(fixedPayload, f1...)
	fixedPayload = append(fixedPayload, f2...)

	// 4 frames for EBML lacing: sizes 10, 15 (+5), 7 (-8), 4 (remaining).
	e0 := bytes.Repeat([]byte{0x10}, 10)
	e1 := bytes.Repeat([]byte{0x20}, 15)
	e2 := bytes.Repeat([]byte{0x30}, 7)
	e3 := bytes.Repeat([]byte{0x40}, 4)
	var ebmlPayload []byte
	ebmlPayload = append(ebmlPayload, 3) // 4 frames - 1
	ebmlPayload = append(ebmlPayload, encodeVINT(10)...)
	ebmlPayload = append(ebmlPayload, encodeSignedVINT(5)...)
	ebmlPayload = append(ebmlPayload, encodeSignedVINT(-8)...)
	ebmlPayload = append(ebmlPayload, e0...)
	ebmlPayload = append(ebmlPayload, e1...)
	ebmlPayload = append(ebmlPayload, e2...)
	ebmlPayload = append(ebmlPayload, e3...)

	tracks := elem(idTracks,
		elem(idTrackEntry,
			elem(idTrackNumber, uintBytes(1)),
			elem(idTrackType, uintBytes(trackTypeAudio)),
			elem(idDefaultDuration, uintBytes(20_000_000)), // 20 ms per frame
			elem(idCodecID, []byte("A_AAC/MPEG4/LC")),
			elem(idAudio,
				elem(idSamplingFrequency, float64Bytes(48000)),
				elem(idChannels, uintBytes(2)),
			),
		),
	)
	cluster := elem(idCluster,
		elem(idTimestamp, uintBytes(0)),
		elem(idSimpleBlock, simpleBlock(1, 0, 0x80|(1<<1), xiphPayload)),    // Xiph
		elem(idSimpleBlock, simpleBlock(1, 100, 0x80|(2<<1), fixedPayload)), // Fixed
		elem(idSimpleBlock, simpleBlock(1, 200, 0x80|(3<<1), ebmlPayload)),  // EBML
	)

	file := append(ebmlHeader("webm"), elem(idSegment, tracks, cluster)...)
	r := bytes.NewReader(file)
	f, err := Open(r, int64(len(file)))
	if err != nil {
		t.Fatalf("Open laced: %v", err)
	}
	if len(f.Tracks) != 1 || f.Tracks[0].Codec != "mp4a" {
		t.Fatalf("tracks = %+v", f.Tracks)
	}
	tr := f.Tracks[0]
	wantFrames := [][]byte{x0, x1, x2, f0, f1, f2, e0, e1, e2, e3}
	wantTimes := []time.Duration{
		0, 20 * time.Millisecond, 40 * time.Millisecond,
		100 * time.Millisecond, 120 * time.Millisecond, 140 * time.Millisecond,
		200 * time.Millisecond, 220 * time.Millisecond, 240 * time.Millisecond, 260 * time.Millisecond,
	}
	if len(tr.Samples) != len(wantFrames) {
		t.Fatalf("samples = %d, want %d", len(tr.Samples), len(wantFrames))
	}
	for i, want := range wantFrames {
		if tr.Samples[i].Show != wantTimes[i] {
			t.Errorf("sample[%d] Show = %v, want %v", i, tr.Samples[i].Show, wantTimes[i])
		}
		if !tr.Samples[i].Key {
			t.Errorf("audio sample[%d] Key = false, want true", i)
		}
		got, err := tr.Read(r, i, nil)
		if err != nil {
			t.Fatalf("Read(%d): %v", i, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("sample[%d] len=%d payload mismatch", i, len(got))
		}
	}
}

func TestUnknownSizeSegmentAndClusters(t *testing.T) {
	tracks := elem(idTracks,
		elem(idTrackEntry,
			elem(idTrackNumber, uintBytes(1)),
			elem(idTrackType, uintBytes(trackTypeVideo)),
			elem(idDefaultDuration, uintBytes(40_000_000)),
			elem(idCodecID, []byte("V_VP9")),
			elem(idVideo, elem(idPixelWidth, uintBytes(640)), elem(idPixelHeight, uintBytes(360))),
		),
	)
	cluster0 := elemUnknown(idCluster,
		elem(idTimestamp, uintBytes(0)),
		elem(idSimpleBlock, simpleBlock(1, 0, 0x80, []byte{1, 2, 3})),
	)
	cluster1 := elemUnknown(idCluster,
		elem(idTimestamp, uintBytes(40)),
		elem(idSimpleBlock, simpleBlock(1, 0, 0x00, []byte{4, 5, 6})),
	)
	cues := elem(idCues, []byte{0xBB, 0x00})

	file := append(ebmlHeader("webm"), elemUnknown(idSegment, tracks, cluster0, cluster1, cues)...)
	r := bytes.NewReader(file)
	f, err := Open(r, int64(len(file)))
	if err != nil {
		t.Fatalf("Open unknown-size: %v", err)
	}
	if len(f.Tracks) != 1 || len(f.Tracks[0].Samples) != 2 {
		t.Fatalf("got %d tracks, samples=%v", len(f.Tracks), f.Tracks)
	}
	if f.Duration != 80*time.Millisecond {
		t.Fatalf("Duration = %v, want 80ms", f.Duration)
	}
	if f.Tracks[0].Samples[1].Show != 40*time.Millisecond {
		t.Fatalf("sample[1].Show = %v, want 40ms", f.Tracks[0].Samples[1].Show)
	}
}

func TestOpenErrors(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"not-ebml", []byte("ftypisom")},
		{"wrong-doctype", append(ebmlHeader("unknown"), elem(idSegment)...)},
		{"no-segment", ebmlHeader("webm")},
		{"truncated-segment", append(ebmlHeader("webm"), []byte{0x18, 0x53, 0x80, 0x67, 0x8F, 0x00}...)},
		{"bad-vint", []byte{0x1A, 0x45, 0xDF, 0xA3, 0x00, 0x00}},
	}
	for _, tc := range cases {
		if _, err := Open(bytes.NewReader(tc.data), int64(len(tc.data))); err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}
}

// A file that is cut off or damaged has the samples before that.
func TestOpenCutFile(t *testing.T) {
	b, err := os.ReadFile("../web/content/testdata/beep.webm")
	if err != nil {
		t.Fatal(err)
	}
	whole, err := Open(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	all, last := len(whole.Tracks[0].Samples), 0
	for n := 0; n <= len(b); n += 1 + len(b)/200 {
		f, err := Open(bytes.NewReader(b[:n]), int64(n))
		if err != nil || len(f.Tracks) == 0 {
			if last > 0 {
				t.Fatalf("%d bytes: %v", n, err)
			}
			continue
		}
		got := len(f.Tracks[0].Samples)
		if got < last || got > all {
			t.Fatalf("%d bytes: %d samples after %d, of %d", n, got, last, all)
		}
		last = got
	}
	if last < all*9/10 {
		t.Errorf("%d samples of %d", last, all)
	}
}
