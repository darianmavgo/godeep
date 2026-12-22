package ave

import "math"

// rate picks each picture's QP so that a film keeps to its bit rate. A
// picture's size halves with about every 6 steps of QP, so size times
// 2^(QP/6) says how much there is in it whatever QP it had; key pictures and
// the others are counted apart. The QP is the lowest, down to best, at which
// a key picture distance of them fits, with what was spent too much or too
// little before spread over the next seconds.
type rate struct {
	best, worst int     // QPs
	budget      float64 // bytes a picture
	fps         float64
	gop         int

	hold   [2]float64 // bytes x 2^(QP/6) of key pictures and the others, 0: none seen
	debt   float64    // bytes over budget so far
	last   int        // the others' QP
	chosen bool
}

const (
	keyBonus   = 2   // a key picture's QP is this much lower: the others build on it
	settleTime = 2.0 // seconds to pay a debt back in
	maxSaving  = 1.0 // seconds of budget that can be saved up
	maxDebt    = 2.0 // seconds of budget a hard passage can cost what comes after it
	maxStep    = 2   // QP from one picture to the next, unless the film is far over
)

func newRate(p *params, bitRate int) *rate {
	fps := float64(p.fpsNum) / float64(p.fpsDen)
	return &rate{best: p.qp, worst: 48, budget: float64(bitRate) / 8 / fps, fps: fps, gop: p.gop}
}

// next is the next picture's QP.
func (r *rate) next(key bool) int {
	if !r.chosen { // nothing is known yet: the middle, rather than a burst
		r.chosen, r.last = true, min(max(r.best, 30), r.worst)
	} else if other := r.hold[1]; other > 0 || r.hold[0] > 0 {
		if other == 0 {
			other = r.hold[0] / 4
		}
		gop := float64(r.gop)
		holds := r.hold[0]*math.Exp2(keyBonus/6.) + (gop-1)*other
		room := gop * max(r.budget-r.debt/(settleTime*r.fps), r.budget/8)
		want := int(math.Ceil(6 * math.Log2(max(holds/room, 1e-3))))
		up := maxStep
		if r.debt > r.budget*r.fps/2 {
			up = 3 * maxStep
		}
		r.last = min(max(want, r.last-maxStep, r.best), r.last+up, r.worst)
	}
	if key {
		return max(r.last-keyBonus, r.best)
	}
	return r.last
}

// done tells how large the picture came out.
func (r *rate) done(key bool, qp, bytes int) {
	kind, keep := 1, 0.75
	if key {
		kind, keep = 0, 0.5
	}
	h := float64(bytes) * math.Exp2(float64(qp)/6)
	if r.hold[kind] > 0 {
		h = r.hold[kind]*keep + h*(1-keep)
	}
	r.hold[kind] = h
	second := r.budget * r.fps
	r.debt = min(max(r.debt+float64(bytes)-r.budget, -maxSaving*second), maxDebt*second)
}
