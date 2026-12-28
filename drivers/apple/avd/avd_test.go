package avd

import (
	"context"
	"encoding/binary"
	"testing"

	"github.com/darianmavgo/puremedia/h264"
	"github.com/darianmavgo/puremedia/h264/clips"
	"github.com/darianmavgo/puremedia/h265"
	h265clips "github.com/darianmavgo/puremedia/h265/clips"
	"github.com/darianmavgo/puremedia/vp9"
	vp9clips "github.com/darianmavgo/puremedia/vp9/clips"
)

// The sizes Linux's fill_comp and v4l2 give for 1920x1088 NV12.
func TestLayout(t *testing.T) {
	l := newLayout(1920, 1088, 8, h264Motion(1920, 1088))
	const y, ym, c, cm = 60 * 34 * 1024, 64 * 64 * 32, 60 * 34 * 512, 64 * 64 * 8
	if l.stride != 1920 || l.uv != 1920*1088 || l.comp != 1920*1088*3/2 || l.comps != [4]uint32{y, 0, y + ym + c, y + ym} {
		t.Errorf("%+v", l)
	}
	if l.mv%256 != 0 || l.mv < l.comp+y+ym+c+cm || l.size != l.mv+121*69*64 {
		t.Errorf("%+v", l)
	}
}

// Every clip's instructions have the lengths Linux's driver sends, and the
// addresses it was given.
func TestInstructions(t *testing.T) {
	for _, c := range clips.All {
		var l layout
		next := uint64(0x2000_0000)
		d := &h264.Stream{Show: func(*h264.Picture) error { return nil }}
		at := func(p *h264.Picture) *target { return p.Data.(*target) }
		d.Decode = func(f *h264.Frame) error {
			l = newLayout(f.SPS.Width(), f.SPS.Height(), f.SPS.DepthLuma, h264Motion(f.SPS.Width(), f.SPS.Height()))
			f.Picture.Data = &target{y: next, uv: next + uint64(l.uv), comp: next + uint64(l.comp), mv: next + uint64(l.mv), stride: l.stride, comps: l.comps}
			next += uint64(l.size+0x3fff) &^ 0x3fff
			h := header(f, scratch{}, at)
			want := 29 // stream_hdr in avd-h264.c, for this decoder
			if !f.IDR {
				want += 7 + 5*len(f.DPB)
			}
			if f.PPS.Lists != nil {
				want += 24 + 32
			}
			if len(h) != want {
				t.Errorf("%s: a header of %d words instead of %d", c.Name, len(h), want)
			}
			if uint64(h[22])<<8 != at(f.Picture).y {
				t.Errorf("%s: luma address %#x", c.Name, h[22])
			}
			for _, s := range f.Slices {
				seg, err := slice(f, s, 0x1_2000_0000, at)
				if err != nil {
					t.Fatal(err)
				}
				if seg[0]&0x1fff != 1 || seg[1] < 0x2000_0000 || int(seg[2]) >= len(s.NAL) {
					t.Errorf("%s: slice data %#x", c.Name, seg[:3])
				}
			}
			return nil
		}
		if err := d.Feed(c.Data); err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
	}
}

// hevcInstructions runs a stream up to the instructions.
func hevcInstructions(b []byte, each func(f *h265.Frame, header []uint32, segments [][]uint32, draws int)) error {
	next := uint64(0x2000_0000)
	at := func(p *h265.Picture) *target { return p.Data.(*target) }
	d := &h265.Stream{Show: func(*h265.Picture) error { return nil }}
	d.Decode = func(f *h265.Frame) error {
		if f.SPS.Width > 4096 || f.SPS.Height > 4096 {
			return context.Canceled
		}
		l := newLayout(f.SPS.Width, f.SPS.Height, f.SPS.DepthLuma, hevcMotion(f.SPS.Width, f.SPS.Height))
		f.Picture.Data = &target{y: next, uv: next + uint64(l.uv), comp: next + uint64(l.comp), mv: next + uint64(l.mv), stride: l.stride, comps: l.comps}
		next += uint64(l.size+0x3fff) &^ 0x3fff
		segments, draws, err := hevcSlices(f, func(int) uint64 { return 0x1_2000_0000 }, at)
		if err != nil {
			return err
		}
		each(f, hevcHeader(f, hevcScratch{}, at), segments, draws)
		return nil
	}
	return d.Feed(b)
}

// The lengths are those of what Linux's avd-hevc.c pushes on this decoder.
func TestHEVCInstructions(t *testing.T) {
	for _, c := range h265clips.All {
		err := hevcInstructions(c.Data, func(f *h265.Frame, h []uint32, segments [][]uint32, draws int) {
			want := 41
			if !f.Intra {
				want += 7 + 5*len(f.DPB)
			}
			if f.SPS.Scaling {
				want += 4 + 24 + 96 + 96 + 32
			}
			if len(h) != want || uint64(h[34])<<8 != f.Data.(*target).y {
				t.Errorf("%s: a header of %d words instead of %d, luma at %#x", c.Name, len(h), want, h[34])
			}
			if draws != 1 || len(segments) != len(f.Slices) {
				t.Errorf("%s: %d tiles, %d segments for %d slices", c.Name, draws, len(segments), len(f.Slices))
			}
			for i, s := range segments {
				if s[0]&0x1fff != 1 || s[0]&(1<<14) == 0 || (s[0]&(1<<13) != 0) != (i == 0) || int(s[2]) >= len(f.Slices[i].NAL) {
					t.Errorf("%s: slice data %#x", c.Name, s[:3])
				}
			}
		})
		if err != nil {
			t.Errorf("%s: %v", c.Name, err)
		}
	}
}

// FuzzHEVC checks that no stream panics on its way to the decoder.
func FuzzHEVC(f *testing.F) {
	for _, c := range h265clips.All {
		f.Add(c.Data[:min(len(c.Data), 4096)])
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		hevcInstructions(b, func(*h265.Frame, []uint32, [][]uint32, int) {})
	})
}

// vp9Instructions runs packets up to the instructions.
func vp9Instructions(packets [][]byte, each func(f *vp9.Frame, header []uint32, tiles [][]uint32)) error {
	next := uint64(0x2000_0000)
	at := func(p *vp9.Picture) *target { return p.Data.(*target) }
	d := &vp9.Stream{Show: func(*vp9.Picture) error { return nil }}
	d.Decode = func(f *vp9.Frame) error {
		l := newLayout(f.Width, f.Height, f.Depth, 0)
		f.Picture.Data = &target{y: next, uv: next + uint64(l.uv), comp: next + uint64(l.comp), stride: l.stride, comps: l.comps}
		next += uint64(l.size+0x3fff) &^ 0x3fff
		each(f, vp9Header(f, vp9Scratch{}, at), vp9Tiles(f, 0x1_2000_0000))
		return nil
	}
	for _, p := range packets {
		if err := d.Feed(p); err != nil {
			return err
		}
	}
	return nil
}

// The lengths are those of what Linux's avd-vp9.c pushes on this decoder.
func TestVP9Instructions(t *testing.T) {
	for _, c := range vp9clips.All {
		packets, err := vp9.Packets(c.Data)
		if err != nil {
			t.Fatal(err)
		}
		err = vp9Instructions(packets, func(f *vp9.Frame, h []uint32, tiles [][]uint32) {
			want := 48
			if !f.Intra() {
				want += 3 + 3*7
			}
			if len(h) != want || uint64(h[42])<<8 != f.Picture.Data.(*target).y {
				t.Errorf("%s: a header of %d words instead of %d, luma at %#x", c.Name, len(h), want, h[42])
			}
			if len(tiles) != 1<<f.TileCols<<f.TileRows || len(vp9Probs(f)) != vp9ProbBytes {
				t.Errorf("%s: %d tiles, %d bytes of probabilities", c.Name, len(tiles), len(vp9Probs(f)))
			}
		})
		if err != nil {
			t.Errorf("%s: %v", c.Name, err)
		}
	}
}

// The counts are where Linux's struct avd_vp9_frame_symbol_counts has them:
// word n holds n.
func TestVP9Counts(t *testing.T) {
	b := make([]byte, vp9CountBytes)
	for i := 0; i < len(b); i += 4 {
		binary.LittleEndian.PutUint32(b[i:], uint32(i/4))
	}
	var c vp9.Counts
	vp9Counts(b, &c)
	const refs = 1 + 4 + 6 + 8 + 528
	if c.TX8[0][0] != 1 || c.More[0][0][0][0][1][0] != 20 || c.More[3][1][1][5][5][0] != refs-1 ||
		c.Coef[0][0][0][0][0][0] != refs || c.More[0][0][0][0][0][1] != refs+3 || c.Coef[0][0][0][0][1][0] != refs+4 ||
		c.Skip[0][0] != refs+2112 || c.HP[1][1] != vp9CountBytes/4-1 {
		t.Errorf("%d %d %d %d %d", c.TX8[0][0], c.More[3][1][1][5][5][0], c.Coef[0][0][0][0][0][0], c.Skip[0][0], c.HP[1][1])
	}
}

// FuzzVP9 checks that no stream panics on its way to the decoder.
func FuzzVP9(f *testing.F) {
	for _, c := range vp9clips.All {
		p, _ := vp9.Packets(c.Data)
		f.Add(p[0][:min(len(p[0]), 3000)], p[1][:min(len(p[1]), 3000)])
	}
	f.Fuzz(func(t *testing.T, a, b []byte) {
		vp9Instructions([][]byte{a, b, b}, func(f *vp9.Frame, _ []uint32, _ [][]uint32) {
			vp9Probs(f)
		})
	})
}
