package avd

import (
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"time"

	h264clips "godeep/pkg/h264/clips"
	h265clips "godeep/pkg/h265/clips"
	"godeep/pkg/h26x"
)

// SelfTest (dev.SelfTester, selftest TestAVD) decodes clips x264 and
// x265 made and
// compares every picture with ffmpeg's software decoder, whose checksums
// are in the clips packages: decoding is exact in both standards.
func (c *Codec) SelfTest(ctx context.Context) (string, error) {
	note := c.Devices()[0] + "\n"
	var failed error
	note += c.damaged(ctx)
	for i, t := range append(append([]h26x.Clip(nil), h264clips.All...), h265clips.All...) {
		n, bad := 0, 0
		var copying time.Duration
		d := c.NewDecoder(nil)
		t.Name = "H.264 " + t.Name
		if i >= len(h264clips.All) {
			d = c.NewHEVCDecoder(nil)
			t.Name = "H.265" + t.Name[5:]
		}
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
		err := d.Decode(ctx, t.Data)
		if err == nil {
			err = d.Flush(ctx)
		}
		took := time.Since(t0) - copying
		d.Close()
		if err == nil && n != len(t.Sums) {
			err = fmt.Errorf("%d pictures instead of %d", n, len(t.Sums))
		}
		if err == nil && bad > 0 {
			err = fmt.Errorf("%d of %d pictures differ from software's", bad, n)
		}
		if err != nil {
			note += fmt.Sprintf("%s: %v\n", t.Name, err)
			failed = errors.Join(failed, fmt.Errorf("%s: %w", t.Name, err))
			if errors.Is(err, errStuck) || ctx.Err() != nil {
				break
			}
			continue
		}
		hw := time.Duration(c.busy.Load() - busy)
		note += fmt.Sprintf("%s: %d pictures, all exactly software's; %.2f ms each in the decoder, %.0f a second with copying out\n",
			t.Name, n, hw.Seconds()*1000/float64(n), float64(n)/took.Seconds())
	}
	note += c.Devices()[0]
	return note, failed
}

// damaged decodes streams with errors in their pictures' data. What comes
// out doesn't matter; the decoder must work afterwards, which the clips
// after it show.
func (c *Codec) damaged(ctx context.Context) string {
	note := ""
	for i, t := range [2]h26x.Clip{h264clips.All[1], h265clips.All[0]} {
		b := append([]byte(nil), t.Data...)
		for at := 1500; at < len(b); at += 701 {
			b[at] ^= 0x5a
		}
		d, kind := c.NewDecoder(nil), "H.264"
		if i == 1 {
			d, kind = c.NewHEVCDecoder(nil), "H.265"
		}
		n := 0
		d.show = func(*Image) error { n++; return nil }
		resets := c.reset.Load()
		t0 := time.Now()
		err := d.Decode(ctx, b)
		d.Close()
		note += fmt.Sprintf("damaged %s: %d pictures in %v, %d resets, then: %v\n", kind, n, time.Since(t0).Round(time.Millisecond), c.reset.Load()-resets, err)
	}
	return note
}
