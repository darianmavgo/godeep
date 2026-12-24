package vp9

import (
	"testing"

	"godeep/pkg/vp9/clips"
)

// A stream joined in the middle is quiet until its next key picture, also
// when it is told to show a picture from before.
func TestJoin(t *testing.T) {
	for _, c := range clips.All {
		packets, err := Packets(c.Data)
		if err != nil {
			t.Fatal(err)
		}
		shown := 0
		s := &Stream{Show: func(*Picture) error { shown++; return nil }, Decode: func(*Frame) error { return nil }}
		if err := s.Feed([]byte{0x88}); err != nil || shown > 0 { // show slot 0
			t.Errorf("%s: %v, %d shown", c.Name, err, shown)
		}
		for _, b := range packets[1:] {
			if err := s.Feed(b); err != nil {
				t.Fatalf("%s: %v", c.Name, err)
			}
		}
	}
}
