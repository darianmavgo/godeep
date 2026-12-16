package h264

import (
	"testing"

	"godeep/pkg/h264/clips"
	"godeep/pkg/h26x"
)

func TestClips(t *testing.T) {
	for _, c := range clips.All {
		shown, last, decoded := 0, int32(-1), 0
		held := map[*Picture]bool{}
		d := &Stream{}
		d.Decode = func(f *Frame) error {
			if f.IDR {
				if len(f.DPB) != 0 {
					t.Errorf("%s: an IDR picture has references", c.Name)
				}
			}
			mbs := 0
			for _, s := range f.Slices {
				if s.FirstMB < mbs {
					t.Errorf("%s: slices out of order", c.Name)
				}
				mbs = s.FirstMB
				off, _ := s.Data(f.PPS.CABAC)
				if off >= len(s.NAL) {
					t.Errorf("%s: a slice without data", c.Name)
				}
				for _, l := range s.Refs {
					for _, r := range l {
						if !held[r] || !r.Busy() {
							t.Errorf("%s: a reference to a picture that isn't kept", c.Name)
						}
					}
				}
			}
			held[f.Picture] = true
			decoded++
			return nil
		}
		d.Show = func(p *Picture) error {
			if p.POC() <= last && p.POC() != 0 {
				t.Errorf("%s: picture order %d after %d", c.Name, p.POC(), last)
			}
			last = p.POC()
			shown++
			return nil
		}
		if err := d.Feed(c.Data); err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		if err := d.Flush(); err != nil {
			t.Fatal(err)
		}
		if shown != len(c.Sums) || decoded != shown {
			t.Errorf("%s: %d decoded and %d shown of %d", c.Name, decoded, shown, len(c.Sums))
		}
	}
}

func TestZigzag(t *testing.T) {
	var seen [64]bool
	for _, v := range zigzag8 {
		seen[v] = true
	}
	for i, ok := range seen {
		if !ok {
			t.Fatal("position never reached:", i)
		}
	}
	// figure 6-6's beginning
	for i, v := range []uint8{0, 1, 8, 16, 9, 2, 3, 10, 17, 24} {
		if zigzag8[i] != v {
			t.Fatal("position", i, "is", zigzag8[i])
		}
	}
}

func TestRawOffset(t *testing.T) {
	nal := []byte{0x65, 0, 0, 3, 1, 0, 0, 3, 0, 9}
	if u := h26x.Unescape(nal); string(u) != string([]byte{0x65, 0, 0, 1, 0, 0, 0, 9}) {
		t.Fatalf("% x", u)
	}
	for n, want := range []int{0, 1, 2, 4, 5, 6, 8, 9} {
		if got := h26x.RawOffset(nal, n); got != want {
			t.Errorf("byte %d: %d, not %d", n, got, want)
		}
	}
}

// FuzzFeed checks that no stream panics or hangs.
func FuzzFeed(f *testing.F) {
	for _, c := range clips.All {
		f.Add(c.Data[:min(len(c.Data), 4096)])
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		d := &Stream{Decode: func(f *Frame) error {
			for _, s := range f.Slices {
				s.Data(f.PPS.CABAC)
			}
			return nil
		}, Show: func(*Picture) error { return nil }}
		d.Feed(b)
		d.Flush()
	})
}
