package content

import (
	"sync/atomic"

	"github.com/darianmavgo/gomium/web/dom"
)

// joint is how the steps of the document in a tab and of the frames in it
// follow each other: history.back() in any of them takes back the last one,
// whoever made it. It belongs to the goroutine of the page of the tab, but for
// the counts.
type joint struct {
	page  *Page        // of the tab
	own   atomic.Int32 // the entries that the tab has
	extra atomic.Int32 // those that the frames add
	steps []jointStep
	at    int // how many of the steps are taken
}

// jointStep is one entry on: of the page itself, or of the frame n in around.
type jointStep struct {
	around   *Page
	n        *dom.Node
	from, to int // on the frame's trail
}

// length is history.length. own is that of p alone.
func (p *Page) historyLength(own int) int {
	if p.joint == nil {
		return own
	}
	if p.iframeDepth == 0 {
		p.joint.own.Store(int32(own))
	}
	return min(50, max(1, int(p.joint.own.Load()))+int(p.joint.extra.Load()))
}

func (j *joint) push(s jointStep) {
	if j == nil {
		return
	}
	for _, s := range j.steps[j.at:] {
		if s.n != nil {
			j.extra.Add(-1)
		}
	}
	j.steps = append(j.steps[:j.at:j.at], s)
	j.at++
	if s.n != nil {
		j.extra.Add(1)
	}
}

// leads goes delta steps on. It moves the frames as soon as no script runs, and
// returns how far the page of the tab has to go.
func (j *joint) leads(delta int) (own int) {
	if j == nil {
		return delta
	}
	moved := map[*dom.Node]jointStep{} // to: where the frame comes to
	for ; delta < 0 && j.at > 0; delta++ {
		j.at--
		if s := j.steps[j.at]; s.n == nil {
			own--
		} else {
			moved[s.n] = jointStep{around: s.around, to: s.from}
		}
	}
	for ; delta > 0 && j.at < len(j.steps); delta-- {
		if s := j.steps[j.at]; s.n == nil {
			own++
		} else {
			moved[s.n] = s
		}
		j.at++
	}
	for n, s := range moved {
		around := s.around
		if around.Runtime == nil {
			continue
		}
		around.Runtime.Post(func() {
			if f := around.frames[n]; f != nil && f.page != nil {
				around.frameGo(n, f, f.page, s.to)
			}
		})
	}
	return own + delta
}

// distance is how far it is to where the frame n is at the entry i of its trail.
func (j *joint) distance(n *dom.Node, now, i int) (delta int, ok bool) {
	if j == nil {
		return 0, false
	}
	is := now
	for k := j.at - 1; k >= 0; k-- {
		if s := j.steps[k]; s.n == n {
			if is = s.from; is == i {
				return k - j.at, true
			}
		}
	}
	for k := j.at; k < len(j.steps); k++ {
		if s := j.steps[k]; s.n == n && s.to == i {
			return k + 1 - j.at, true
		}
	}
	return 0, false
}

// went notes that the page of the tab has gone delta of its own entries on.
func (j *joint) went(delta int) {
	if j == nil {
		return
	}
	for ; delta < 0 && j.at > 0; j.at-- {
		if j.steps[j.at-1].n == nil {
			delta++
		}
	}
	for ; delta > 0 && j.at < len(j.steps); j.at++ {
		if j.steps[j.at].n == nil {
			delta--
		}
	}
}
