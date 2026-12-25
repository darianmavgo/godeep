package snap

import (
	"testing"

	"godeep/pkg/web/dom"
)

func cards(loose bool, stops ...bool) *Box {
	b := &Box{Axes: [2]bool{true, false}, Rect: Rect{0, 0, 300, 100}, Most: [2]float64{1200, 0}, Loose: loose, Near: [2]float64{100, 33}}
	for i := range 5 {
		x := float64(i) * 300
		b.Areas = append(b.Areas, Area{Node: &dom.Node{Tag: string(rune('a' + i))}, Rect: Rect{x, 0, x + 250, 100}, Align: [2]Align{Start, None}, In: -1, Stop: i < len(stops) && stops[i]})
	}
	return b
}

func TestFind(t *testing.T) {
	across := [2]bool{true, false}
	for _, c := range []struct {
		name  string
		box   *Box
		way   Way
		to    float64
		snaps bool
	}{
		{"nearest", cards(false), To([2]float64{430, 0}, across), 300, true},
		{"past the middle", cards(false), To([2]float64{470, 0}, across), 600, true},
		{"far from any", cards(true), To([2]float64{450, 0}, across), 450, false},
		{"near one", cards(true), To([2]float64{390, 0}, across), 300, true},
		{"the other axis", cards(false), To([2]float64{40, 5}, [2]bool{false, true}), 40, false},
		{"a key", cards(false), Toward([2]float64{300, 0}, [2]float64{40, 0}), 600, true},
		{"a key back", cards(false), Toward([2]float64{300, 0}, [2]float64{-40, 0}), 0, true},
		{"a key at the end", cards(false), Toward([2]float64{1200, 0}, [2]float64{40, 0}), 1200, true},
		{"by a distance", cards(false), By([2]float64{0, 0}, [2]float64{950, 0}), 900, true},
		{"by a distance over a stop", cards(false, false, false, true), By([2]float64{0, 0}, [2]float64{950, 0}), 600, true},
		{"a page", cards(false), Page([2]float64{0, 0}, [2]float64{1, 0}, [2]float64{300, 100}), 300, true},
	} {
		at, target, ok := c.box.Find(c.way)
		if at[0] != c.to || ok != c.snaps {
			t.Errorf("%s: %v %v, want %v %v", c.name, at, ok, c.to, c.snaps)
		}
		if ok && target[0] != c.box.Areas[int(c.to/300)].Node {
			t.Errorf("%s: another target", c.name)
		}
	}
}

// After a layout it stays with what it was snapped to.
func TestStay(t *testing.T) {
	b := cards(false)
	b.Target[0] = b.Areas[3].Node
	if at, _, ok := b.Find(Stay([2]float64{300, 0})); !ok || at[0] != 900 {
		t.Errorf("%v %v", at, ok)
	}
	b.Target[0] = &dom.Node{}
	if at, _, ok := b.Find(Stay([2]float64{310, 0})); !ok || at[0] != 300 {
		t.Errorf("without its target: %v %v", at, ok)
	}
}
