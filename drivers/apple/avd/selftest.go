package avd

import (
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"time"

	h264clips "github.com/darianmavgo/puremedia/h264/clips"
	h265clips "github.com/darianmavgo/puremedia/h265/clips"
	"github.com/darianmavgo/puremedia/h26x"
	"github.com/darianmavgo/puremedia/vp9"
	vp9clips "github.com/darianmavgo/puremedia/vp9/clips"
)

// tests are the clips of each codec.
var tests = []struct {
	codec string
	clips []h26x.Clip
	open  func(*Codec) *Decoder
}{
	{"H.264", h264clips.All, func(c *Codec) *Decoder { return c.NewDecoder(nil) }},
	{"H.265", h265clips.All, func(c *Codec) *Decoder { return c.NewHEVCDecoder(nil) }},
	{"VP9", vp9clips.All, func(c *Codec) *Decoder { return c.NewVP9Decoder(nil) }},
}

// decodeClip decodes a whole clip; VP9's come in packets.
func (d *Decoder) decodeClip(ctx context.Context, codec string, b []byte) error {
	packets := [][]byte{b}
	if codec == "VP9" {
		var err error
		if packets, err = vp9.Packets(b); err != nil {
			return err
		}
	}
	for _, p := range packets {
		if err := d.Decode(ctx, p); err != nil {
			return err
		}
	}
	return d.Flush(ctx)
}

// SelfTest (dev.SelfTester, selftest TestAVD) decodes clips that x264, x265
// and libvpx made and compares every picture with what software decoders
// get, whose checksums are in the clips packages: decoding is exact in all
// three standards.
func (c *Codec) SelfTest(ctx context.Context) (string, error) {
	note := c.Devices()[0] + "\n"
	var failed error
	note += c.damaged(ctx)
	for _, test := range tests {
		for _, t := range test.clips {
			t.Name = test.codec + " " + t.Name
			s, err := c.clip(ctx, test.codec, t, test.open(c))
			note += s
			if err != nil {
				note += fmt.Sprintf("%s: %v\n", t.Name, err)
				failed = errors.Join(failed, fmt.Errorf("%s: %w", t.Name, err))
			}
			if errors.Is(err, errStuck) || ctx.Err() != nil {
				return note + c.Devices()[0], failed
			}
		}
	}
	return note + c.Devices()[0], failed
}

// clip decodes one clip and compares it.
func (c *Codec) clip(ctx context.Context, codec string, t h26x.Clip, d *Decoder) (note string, err error) {
	n, bad := 0, 0
	var copying time.Duration
	d.show = func(im *Image) error {
		t0 := time.Now()
		got := h26x.Sum{Y: crc32.ChecksumIEEE(im.Y), CbCr: crc32.ChecksumIEEE(im.CbCr)}
		if n >= len(t.Sums) {
			return errors.New("more pictures than the clip has")
		}
		if got != t.Sums[n] {
			if bad++; bad == 1 {
				note += fmt.Sprintf("%s: picture %d differs (luma right %v, chroma right %v); checksums of its 16-line bands:",
					t.Name, n, got.Y == t.Sums[n].Y, got.CbCr == t.Sums[n].CbCr)
				for y := 0; y+16 <= im.Height && y < 320; y += 16 {
					note += fmt.Sprintf(" %08x", crc32.ChecksumIEEE(im.Y[y*im.Stride:(y+16)*im.Stride]))
				}
				note += fmt.Sprintf(" first bytes % x\n", im.Y[:16])
			}
		}
		n++
		copying += time.Since(t0) // the checksums
		return nil
	}
	busy, t0 := c.busy.Load(), time.Now()
	err = d.decodeClip(ctx, codec, t.Data)
	took := time.Since(t0) - copying
	d.Close()
	if err == nil && n != len(t.Sums) {
		err = fmt.Errorf("%d pictures instead of %d", n, len(t.Sums))
	}
	if err == nil && bad > 0 {
		err = fmt.Errorf("%d of %d pictures differ from software's", bad, n)
	}
	if err != nil {
		return note, err
	}
	hw := time.Duration(c.busy.Load() - busy)
	note += fmt.Sprintf("%s: %d pictures, all exactly software's; %.2f ms each in the decoder, %.0f a second with copying out\n",
		t.Name, n, hw.Seconds()*1000/float64(n), float64(n)/took.Seconds())
	return note, nil
}

// damaged decodes streams with errors in their pictures' data. What comes
// out doesn't matter; the decoder must work afterwards, which the clips
// after it show.
func (c *Codec) damaged(ctx context.Context) string {
	note := ""
	for _, test := range tests {
		b := append([]byte(nil), test.clips[0].Data...)
		for at := 1500; at < len(b); at += 701 {
			b[at] ^= 0x5a
		}
		d, n := test.open(c), 0
		d.show = func(*Image) error { n++; return nil }
		resets := c.reset.Load()
		t0 := time.Now()
		err := d.decodeClip(ctx, test.codec, b)
		d.Close()
		note += fmt.Sprintf("damaged %s: %d pictures in %v, %d resets, then: %v\n", test.codec, n, time.Since(t0).Round(time.Millisecond), c.reset.Load()-resets, err)
	}
	return note
}
