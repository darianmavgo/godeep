package vp9

import (
	"slices"
	"testing"

	"godeep/pkg/vp9/clips"
)

func TestClips(t *testing.T) {
	seen, left := map[string]bool{}, map[int]int{}
	for _, c := range clips.All {
		packets, err := Packets(c.Data)
		if err != nil {
			t.Fatal(err)
		}
		shown, sizes := 0, []int{}
		s := &Stream{Show: func(p *Picture) error {
			shown++
			if len(sizes) == 0 || sizes[len(sizes)-1] != p.Width {
				sizes = append(sizes, p.Width)
			}
			return nil
		}}
		s.Decode = func(f *Frame) error {
			for _, r := range f.Refs {
				if (r == nil) != f.Intra() || r != nil && !r.Busy() {
					t.Errorf("%s: a reference isn't kept", c.Name)
				}
			}
			// Reading the wrong symbols wouldn't end where the header does.
			if left[f.left]++; f.left < 1 || f.left > 8 {
				t.Errorf("%s: %d bits left of the compressed header", c.Name, f.left)
			}
			end := 0
			for _, tile := range f.Tiles {
				if tile.X1 <= tile.X0 || tile.Y1 <= tile.Y0 || tile.Size <= 0 {
					t.Errorf("%s: tile %+v", c.Name, tile)
				}
				end = tile.Offset + tile.Size
			}
			if w, h := f.Superblocks(); end != len(f.Data) || f.Tiles[len(f.Tiles)-1].X1 != w || f.Tiles[len(f.Tiles)-1].Y1 != h {
				t.Errorf("%s: the tiles don't cover the picture", c.Name)
			}
			for name, on := range map[string]bool{"compound": f.ReferenceMode != SingleReference, "hidden": !f.Show, "switchable": f.Filter == FilterSwitchable,
				"segments": f.Seg.Enabled, "temporal": f.Seg.Temporal, "temporal without data": f.Seg.Temporal && !f.Seg.UpdateData, "no adaptation": !f.Adapt,
				"lossless": f.Lossless(), "tiles": len(f.Tiles) > 4, "10 bits": f.Depth == 10, "select": f.TXMode == TXSelect, "motion": f.PrevMotion,
				"scaled": !f.Intra() && f.Refs[0].Width != f.Width} {
				seen[name] = seen[name] || on
			}
			return nil
		}
		for i, p := range packets {
			if err := s.Feed(p); err != nil {
				t.Fatalf("%s: packet %d: %v", c.Name, i, err)
			}
		}
		if shown != len(c.Sums) {
			t.Errorf("%s: %d pictures of %d", c.Name, shown, len(c.Sums))
		}
		if c.Name == "resize" && !slices.Equal(sizes, []int{640, 480, 320}) {
			t.Error(sizes)
		}
	}
	t.Log("seen:", seen, "bits left:", left)
}

// What an encoder would write is decoded as it was.
func TestRemap(t *testing.T) {
	if len(remap) != 255 || remap[0] != 7 || remap[19] != 254 || remap[20] != 1 || remap[26] != 8 || remap[254] != 253 {
		t.Error(len(remap), remap)
	}
}

func TestMerge(t *testing.T) {
	for _, c := range []struct {
		p       uint8
		a, b, f uint32
		want    uint8
	}{{100, 0, 0, 128, 100}, {128, 20, 0, 128, 192}, {128, 0, 1000, 128, 65}, {200, 5, 5, 128, 182}} {
		p := c.p
		merge(&p, c.a, c.b, 20, c.f)
		if p != c.want {
			t.Errorf("%+v: %d", c, p)
		}
	}
	// Every tree uses each symbol once.
	for _, nodes := range [][][2]int{treePair, treeThree, treeFour, treeInter, treeIntra, treeClass} {
		var leaves []int
		for _, n := range nodes {
			for _, x := range n {
				if x < 0 {
					leaves = append(leaves, ^x)
				}
			}
		}
		slices.Sort(leaves)
		for i, l := range leaves {
			if i != l || len(leaves) != len(nodes)+1 {
				t.Error(nodes)
			}
		}
	}
}

func FuzzFeed(f *testing.F) {
	for _, c := range clips.All {
		p, _ := Packets(c.Data)
		for _, b := range p[:3] {
			f.Add(p[0], b)
		}
	}
	f.Fuzz(func(t *testing.T, a, b []byte) {
		s := &Stream{Decode: func(*Frame) error { return nil }, Show: func(*Picture) error { return nil }}
		s.Feed(a)
		s.Feed(b)
		s.Feed(b)
	})
}
