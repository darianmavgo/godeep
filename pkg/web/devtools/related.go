package devtools

import (
	"cmp"
	"errors"
	"slices"

	"godeep/pkg/web/content"
)

// Target.autoAttachRelated: the browser's session attaches to a target and to what comes in
// it, as that one's own session does with setAutoAttach (TargetHandler::AutoAttachRelated).

// related is a target whose own ones the client wants to have.
type related struct {
	t     *wholeTargets
	in    *Profile
	wait  bool
	quiet *Session           // with the target, which the client doesn't know of; nil for a tab
	of    *content.Inspected // nil for a page and a tab
	over  bool
}

func (t *wholeTargets) autoAttachRelated(c *Call) (any, error) {
	var in struct {
		Target string        `json:"targetId"`
		Wait   bool          `json:"waitForDebuggerOnStart"`
		Filter []filterEntry `json:"filter"`
	}
	if err := cmp.Or(need(c, "targetId", "waitForDebuggerOnStart"), c.Bind(&in)); err != nil {
		return nil, err
	}
	m := t.describe(in.Target)
	switch {
	case m == nil:
		return nil, noTarget
	case m["type"] == "shared_worker" || m["type"] == "worklet":
		return nil, invalid("Target does not support auto-attaching")
	}
	if t.filter != nil {
		t.filter = nil
		t.holds.Store(false)
		t.detachOwn()
	}
	t.near = filterOr(in.Filter)
	if t.takes(in.Target) {
		t.attach(in.Target, true, false, nil)
	}
	r := t.related[in.Target]
	if r == nil {
		if r = t.relate(in.Target); r == nil {
			return nil, noTarget
		}
		t.related[in.Target] = r
	}
	r.wait = in.Wait
	r.versions()
	if r.quiet == nil {
		if w, _, itself := t.b.tab(in.Target); itself && t.takes(w.ID()) {
			t.attach(w.ID(), true, false, nil)
		}
		return nil, nil
	}
	answer := c.Later()
	r.quiet.target.Do(func(*content.Page) {
		k := r.quiet.kids.Load()
		k.filter, k.wait = []filterEntry{{}}, in.Wait
		k.watch()
		t.b.host.Do(func() { answer(nil, nil) }) // after what is there already
	})
	return nil, nil
}

// takes reports whether the client wants to have a target that is related to another and
// that it has not.
func (t *wholeTargets) takes(id string) bool {
	m := t.describe(id)
	return m != nil && t.near != nil && fits(t.near, m["type"].(string)) && !slices.ContainsFunc(t.with, func(j *linked) bool { return j.auto && j.target == id })
}

func (t *wholeTargets) relate(id string) *related {
	r := &related{t: t}
	w, p, itself := t.b.tab(id)
	if itself {
		return r
	}
	var of Target
	if w != nil {
		of, r.in = t.b.host.Tab(w), p
	}
	for _, k := range t.workers {
		if k.ID() == id {
			of, r.in, r.of = inspected{k.Inspected}, k.in, k.Inspected
		}
	}
	if of == nil {
		return nil
	}
	if r.quiet = t.s.attach(of, newSessionID(), nil, ""); r.quiet == nil {
		return nil
	}
	if v, ok := of.(Visited); ok {
		v.Joined(r.quiet)
	}
	r.quiet.watches(r.came)
	return r
}

// watches begins s with nothing but the watch of what comes in its target.
func (s *Session) watches(came func(*content.Inspected, bool)) {
	t := &targets{s: s, attached: map[*content.Inspected]*attached{}, told: map[*content.Inspected]bool{}, to: came}
	s.kids.Store(t)
	s.target.Do(func(p *content.Page) {
		s.page = p
		s.join(p)
		s.parts["Target"] = Part{Page: func(*content.Page) { t.watch() }, Close: t.close}
	})
}

// came is told on any goroutine of what is in the target, or comes there.
func (r *related) came(i *content.Inspected, held bool) {
	t := r.t
	address, title := i.Describe()
	t.b.host.Do(func() {
		if !t.over && !r.over {
			t.comesAs = &[2]string{address, title}
			defer func() { t.comesAs = nil }()
			t.knows(&staff{Inspected: i, in: r.in})
			var owes func()
			if held {
				owes = i.Resume
			}
			if t.takes(i.ID()) && t.attach(i.ID(), true, held, owes) != nil {
				return
			}
		}
		if held {
			i.Resume()
		}
	})
}

// knows has w among the workers and frames before the browser tells of it.
func (t *wholeTargets) knows(w *staff) {
	if !slices.ContainsFunc(t.workers, func(o *staff) bool { return o.Inspected == w.Inspected }) {
		w.ahead = true
		t.workers = append(t.workers, w)
		t.find(w.ID())
	}
}

// listed reports whether w is there already, by knows.
func (t *wholeTargets) listed(w *staff) (is, ahead bool) {
	for _, o := range t.workers {
		if o.Inspected == w.Inspected {
			ahead, o.ahead = o.ahead, false
			return true, ahead
		}
	}
	return false, false
}

// versions attaches to the newer versions that there are of a service worker.
func (r *related) versions() {
	for _, w := range slices.Clone(r.t.workers) {
		if r.of != nil && w.in == r.in && w.Updates(r.of) && r.t.takes(w.ID()) {
			r.t.attach(w.ID(), true, false, nil)
		}
	}
}

// updated attaches to w, a service worker that is new, if it is a newer version of one that
// the client has asked for. It reports whether w waits for the client.
func (t *wholeTargets) updated(w *staff, held bool) (waits bool) {
	for _, r := range t.related {
		if r.of == nil || w.in != r.in || !w.Updates(r.of) || !t.takes(w.ID()) {
			continue
		}
		waits = held && r.wait
		var owes func()
		if waits {
			owes = w.Resume
		}
		return t.attach(w.ID(), true, waits, owes) != nil && waits
	}
	return false
}

// unrelate forgets all that autoAttachRelated has asked for.
func (t *wholeTargets) unrelate() {
	for id := range t.related {
		t.forgets(id)
	}
	t.near = nil
}

func (t *wholeTargets) forgets(id string) {
	r := t.related[id]
	if r == nil {
		return
	}
	delete(t.related, id)
	if r.over = true; r.quiet != nil {
		r.quiet.Close()
	}
}

func (t *wholeTargets) detachOwn() {
	for _, j := range slices.Clone(t.with) {
		if j.auto {
			t.detach(j)
		}
	}
}

var onlyBrowser = errors.New("Target.autoAttachRelated is only supported on the Browser target")
