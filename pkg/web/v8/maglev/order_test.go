package maglev

import (
	"math/rand"
	"testing"
)

// Moves done in order have the effect of all of them at once.
func TestOrder(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for range 20000 {
		n := 1 + r.Intn(6)
		var moves []Move
		var was, want, got [2][8]int
		for rep := range 2 {
			for i := range 7 {
				was[rep][i] = 10*rep + i + 1
			}
		}
		want = was
		for rep := range 2 {
			for _, dst := range r.Perm(7)[:n] {
				if src := r.Intn(7); src != dst {
					moves = append(moves, Move{Rep: Rep(rep), Dst: dst, Src: src})
					want[rep][dst] = was[rep][src]
				}
			}
		}
		got = was
		l := order(append([]Move(nil), moves...), [4]int{7, 7, 7, 7})
		for _, m := range l {
			got[m.Rep][m.Dst] = got[m.Rep][m.Src]
		}
		for rep := range 2 {
			got[rep][7] = 0
		}
		if got != want {
			t.Fatalf("%v became %v: got %v, want %v", moves, l, got, want)
		}
	}
}
