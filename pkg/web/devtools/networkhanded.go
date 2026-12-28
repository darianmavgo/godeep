package devtools

import "sync"

// handed is the rest of the request for the document of a frame that became a target of its
// own by it. In Chromium the page's session hears of the request and its answer, from the
// browser, and that of the frame hears of what follows, from the frame's own process.
type handed struct {
	r *request

	mu    sync.Mutex
	steps []any
	to    *network // that of the frame's session, once it is enabled and the frame goes on
}

func (h *handed) add(step any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.to != nil {
		h.to.step(step)
		return
	}
	h.steps = append(h.steps, step)
}

func (h *handed) give(to *network) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.to != nil {
		return
	}
	h.to = to
	to.mu.Lock()
	r := *h.r
	to.open[r.id] = &r
	to.mu.Unlock()
	for _, step := range h.steps {
		to.step(step)
	}
	h.steps = nil
}

// waits reports whether it is open yet if the frame of r, whose document r brings, becomes
// another target. One of the same site does so only by its sandbox.
func (n *network) waits(r *request) bool {
	return r.id == r.sent.Document && r.sent.Frame != "" && r.sent.Frame != n.s.FrameID() && (r.sent.Sealed || !sameSite(r.sent)) && typeOfSent(r.sent) == "Document" && n.seen[r.sent.Frame] != r.id
}

// loads is step for what comes after the answer.
func (n *network) loads(id string, step any) {
	switch r := n.open[id]; {
	case r == nil:
	case r.handed != nil:
		r.handed.add(step)
	case n.waits(r):
		r.steps = append(r.steps, step)
	default:
		n.loaded(r, step)
	}
}

// settles comes when the client knows what a frame shows: far says that it is another target.
func (n *network) settles(frame string, far bool) {
	for id, r := range n.open {
		if r.id != r.sent.Document || r.sent.Frame != frame || r.handed != nil || r.head == nil {
			continue
		}
		steps := r.steps
		r.steps = nil
		if far && n.seen[frame] != id {
			if n.given == nil {
				n.given = map[string]*handed{}
			}
			r.handed = &handed{r: &request{id: id, sent: r.sent, told: r.told, head: r.head, denied: r.denied}, steps: steps}
			n.given[frame] = r.handed
			continue
		}
		for _, step := range steps {
			n.loaded(r, step)
		}
	}
}

// takes has the frame's session go on with the request for its document, unless the frame
// still waits for the client.
func (n *network) takes() {
	s := n.s
	if s.from == nil || !n.listens.Load() || s.holds() {
		return
	}
	if from := s.from.lends.Load(); from != nil {
		from.mu.Lock()
		h := from.given[s.FrameID()]
		delete(from.given, s.FrameID())
		from.mu.Unlock()
		if h != nil {
			h.give(n)
		}
	}
}

// holds reports whether the target of s waits for the client.
func (s *Session) holds() bool {
	s.root.mu.Lock()
	defer s.root.mu.Unlock()
	return s.resume != nil
}
