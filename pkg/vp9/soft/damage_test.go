package soft

import (
	"encoding/binary"
	"math/rand/v2"
	"testing"

	"godeep/pkg/vp9"
	"godeep/pkg/vp9/clips"
	"godeep/pkg/yuv"
)

// feed decodes packets that may be anything: errors are fine, panics aren't,
// and what is shown has to be whole.
func feed(t testing.TB, packets [][]byte, run func(int, func(int))) (shown, failed int) {
	var im yuv.Image
	d := &Decoder{Run: run, Show: func(p *Picture) error {
		shown++
		p.Fill(&im)
		return nil
	}}
	for _, p := range packets {
		if d.Decode(p) != nil {
			failed++
		}
	}
	return shown, failed
}

// TestDamage flips, cuts, drops and swaps parts of the clips.
func TestDamage(t *testing.T) {
	rounds := 12
	if testing.Short() {
		rounds = 2
	}
	r := rand.New(rand.NewPCG(9, 9))
	shown, failed := 0, 0
	for _, c := range clips.All {
		packets, err := vp9.Packets(c.Data)
		if err != nil {
			t.Fatal(err)
		}
		packets = packets[:min(len(packets), 40)]
		for round := range rounds {
			bad := make([][]byte, len(packets))
			for i, p := range packets {
				if r.IntN(4) > 0 {
					bad[i] = p
					continue
				}
				p = append([]byte(nil), p...)
				switch r.IntN(5) {
				case 0: // anywhere
					for range 1 + r.IntN(8) {
						p[r.IntN(len(p))] ^= 1 << r.IntN(8)
					}
				case 1: // in the headers
					for range 1 + r.IntN(3) {
						p[r.IntN(min(len(p), 24))] = byte(r.Uint32())
					}
				case 2:
					p = p[:r.IntN(len(p))]
				case 3:
					p = packets[r.IntN(len(packets))]
				case 4:
					for j := r.IntN(len(p)); j < len(p); j++ {
						p[j] = byte(r.Uint32())
					}
				}
				bad[i] = p
			}
			run := parallel
			if round&1 == 0 {
				run = nil
			}
			s, f := feed(t, bad, run)
			shown, failed = shown+s, failed+f
		}
	}
	if shown == 0 || failed == 0 {
		t.Errorf("%d pictures shown and %d packets refused", shown, failed)
	}
	t.Logf("%d pictures shown, %d packets refused", shown, failed)
}

// TestTooLarge has a key picture that says it is 65536 samples a side.
func TestTooLarge(t *testing.T) {
	packets, err := vp9.Packets(clips.All[0].Data)
	if err != nil {
		t.Fatal(err)
	}
	p := append([]byte(nil), packets[0]...)
	// 2 bits marker, 2 profile, 4 flags, 24 sync, 3+1 colour, then the sizes.
	for i := 36; i < 68; i++ {
		p[i/8] |= 0x80 >> (i % 8)
	}
	d := &Decoder{Show: func(*Picture) error { return nil }}
	if err := d.Decode(p); err == nil {
		t.Error("it was taken")
	}
}

// FuzzDecode takes packets, each after its length in 2 bytes.
func FuzzDecode(f *testing.F) {
	for _, c := range clips.All {
		packets, err := vp9.Packets(c.Data)
		if err != nil {
			f.Fatal(err)
		}
		var b []byte
		for _, p := range packets[:min(len(packets), 3)] {
			if len(p) < 1<<16 {
				b = append(binary.LittleEndian.AppendUint16(b, uint16(len(p))), p...)
			}
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		var packets [][]byte
		for len(b) > 2 && len(packets) < 4 {
			n := min(int(binary.LittleEndian.Uint16(b)), len(b)-2)
			packets = append(packets, b[2:2+n])
			b = b[2+n:]
		}
		feed(t, packets, nil)
	})
}
