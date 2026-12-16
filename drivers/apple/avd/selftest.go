package avd

import (
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"time"

	"godeep/pkg/h264/clips"
)

// SelfTest (dev.SelfTester, selftest TestAVD) decodes clips x264 made and
// compares every picture with ffmpeg's software decoder, whose checksums
// are in the clips package: H.264 decoding is exact.
func (c *Codec) SelfTest(ctx context.Context) (string, error) {
	note := c.Devices()[0] + "\n"
	var failed error
	for _, t := range clips.All {
		n, bad := 0, 0
		var copying time.Duration
		d := c.NewDecoder(nil)
		d.show = func(im *Image) error {
			t0 := time.Now()
			got := clips.Sum{Y: crc32.ChecksumIEEE(im.Y), CbCr: crc32.ChecksumIEEE(im.CbCr)}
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
			copying += time.Since(t0)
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
