package h265

import (
	"slices"
	"testing"

	"godeep/pkg/h265/clips"
)

func TestClips(t *testing.T) {
	for _, c := range clips.All {
		shown, last, decoded := 0, int32(-1), 0
		held := map[*Picture]bool{}
		d := &Stream{}
		d.Decode = func(f *Frame) error {
			if f.IDR && len(f.DPB) != 0 {
				t.Errorf("%s: an IDR picture has references", c.Name)
			}
			for _, s := range f.Slices {
				if s.Offset >= len(s.NAL) {
					t.Errorf("%s: a slice without data", c.Name)
				}
				for _, l := range s.Refs {
					for _, r := range l {
						if !held[r] || !r.Busy() || !slices.Contains(f.DPB, r) {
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
			if p.POC <= last && p.POC != 0 {
				t.Errorf("%s: picture order %d after %d", c.Name, p.POC, last)
			}
			last = p.POC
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

// Example values from the standard: 6.5.3's scan and 7-61's derived set.
func TestDiagonal(t *testing.T) {
	if want := []uint8{0, 4, 1, 8, 5, 2, 12, 9, 6, 3, 13, 10, 7, 14, 11, 15}; !slices.Equal(diag4, want) {
		t.Errorf("%v", diag4)
	}
}

func TestBounds(t *testing.T) {
	s := &SPS{Width: 1920, Height: 1080, MinCB: 3, DiffCB: 3} // 30x17
	cols, rows := (&PPS{NumCols: 4, NumRows: 3}).Bounds(s)
	if !slices.Equal(cols, []int{0, 7, 15, 22, 30}) || !slices.Equal(rows, []int{0, 5, 11, 17}) {
		t.Error(cols, rows)
	}
	cols, rows = (&PPS{NumCols: 3, NumRows: 1, Cols: []int{5, 6}, Rows: []int{}}).Bounds(s)
	if !slices.Equal(cols, []int{0, 5, 11, 30}) || !slices.Equal(rows, []int{0, 17}) {
		t.Error(cols, rows)
	}
}
