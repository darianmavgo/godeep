package soft

import (
	"encoding/binary"
	"hash/crc32"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"godeep/pkg/h26x"
	"godeep/pkg/vp9"
	"godeep/pkg/vp9/clips"
)

// parallel runs f on every core.
func parallel(n int, f func(int)) {
	var next atomic.Int32
	var all sync.WaitGroup
	for range min(n, runtime.GOMAXPROCS(0)) {
		all.Go(func() {
			for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
				f(i)
			}
		})
	}
	all.Wait()
}

// sumOf is the checksums of a picture as NV12, or P010.
func sumOf(p *Picture) (s h26x.Sum) {
	var y, c []byte
	if p.low != nil {
		w := (p.Width + 1) / 2
		for i := range p.Height {
			y = append(y, p.low.p[0][i*p.low.stride[0]:][:p.Width]...)
		}
		for i := range (p.Height + 1) / 2 {
			for x := range w {
				c = append(c, p.low.p[1][i*p.low.stride[1]+x], p.low.p[2][i*p.low.stride[2]+x])
			}
		}
	} else {
		word := func(to []byte, v uint16) []byte { return binary.LittleEndian.AppendUint16(to, v<<(16-p.Depth)) }
		for i := range p.Height {
			for _, v := range p.high.p[0][i*p.high.stride[0]:][:p.Width] {
				y = word(y, v)
			}
		}
		for i := range (p.Height + 1) / 2 {
			for x := range (p.Width + 1) / 2 {
				c = word(word(c, p.high.p[1][i*p.high.stride[1]+x]), p.high.p[2][i*p.high.stride[2]+x])
			}
		}
	}
	return h26x.Sum{Y: crc32.ChecksumIEEE(y), CbCr: crc32.ChecksumIEEE(c)}
}

func TestClips(t *testing.T) {
	for _, c := range clips.All {
		for name, run := range map[string]func(int, func(int)){"alone": nil, "parallel": parallel} {
			t.Run(c.Name+"/"+name, func(t *testing.T) {
				packets, err := vp9.Packets(c.Data)
				if err != nil {
					t.Fatal(err)
				}
				n := 0
				d := &Decoder{Run: run, Show: func(p *Picture) error {
					if s := sumOf(p); n >= len(c.Sums) || s != c.Sums[n] {
						t.Fatalf("picture %d: %x, not %x", n, s, c.Sums[min(n, len(c.Sums)-1)])
					}
					n++
					return nil
				}}
				for i, p := range packets {
					if err := d.Decode(p); err != nil {
						t.Fatalf("packet %d: %v", i, err)
					}
				}
				if n != len(c.Sums) {
					t.Errorf("%d pictures of %d", n, len(c.Sums))
				}
			})
		}
	}
}
