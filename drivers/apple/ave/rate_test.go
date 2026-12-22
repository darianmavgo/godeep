package ave

import "testing"

func testRate(t *testing.T) *rate {
	p, err := Params{Width: 1920, Height: 1080, FPSNum: 30, FPSDen: 1, GOP: 15, Quality: 68, Profile: High}.resolve()
	if err != nil {
		t.Fatal(err)
	}
	return newRate(&p, 8e6)
}

func TestRateArithmetic(t *testing.T) {
	r := testRate(t)
	if r.budget != 8e6/8/30 {
		t.Fatalf("budget %v", r.budget)
	}
	if qp := r.next(true); qp != 28 {
		t.Errorf("the first key picture has QP %d", qp)
	}
	// Pictures exactly on budget at QP 30: nothing to change but the room
	// key pictures take.
	r.done(true, 30, int(r.budget))
	r.done(false, 30, int(r.budget))
	if qp := r.next(false); qp < 30 || qp > 31 {
		t.Errorf("on budget at QP 30 the next is %d", qp)
	}
	// Six times too large: up by steps, never past the worst.
	last := r.last
	for range 60 {
		r.done(false, r.last, int(6*r.budget))
		qp := r.next(false)
		if qp < last || qp > last+3*maxStep || qp > r.worst {
			t.Fatalf("QP %d after %d with pictures too large", qp, last)
		}
		last = qp
	}
	if last != r.worst {
		t.Errorf("QP %d after two seconds of too much", last)
	}
	// Almost nothing in the pictures: down to the best and no further, and
	// what is saved up is bounded.
	for range 120 {
		r.done(false, r.last, 100)
		if qp := r.next(false); qp < last-maxStep || qp < r.best {
			t.Fatalf("QP %d after %d with small pictures", qp, last)
		}
		last = r.last
	}
	for range 120 {
		r.done(false, r.last, 100)
		last = r.next(false)
	}
	if last != r.best || r.next(true) != r.best || r.debt < -maxSaving*r.budget*r.fps {
		t.Errorf("QP %d (best %d), debt %v", last, r.best, r.debt)
	}
}
