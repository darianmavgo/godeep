package devtools

import (
	"slices"

	"godeep/pkg/web/content"
)

// lastingBodies keeps bodies for longer than the page that asked for them, if the client wants
// that (services/network/devtools_durable_msg_collector.cc). What it has stays when the
// client no longer wants it, until the end of the session.
type lastingBodies struct {
	on   bool
	only bool // the page's own process keeps none: configureDurableMessages said so, not enable
	most int  // bytes; it only grows, as in Chromium
	size int
	all  map[string][]byte
	line []string // of all, the oldest first
}

// add keeps the body of r, and forgets older ones for it.
func (l *lastingBodies) add(r *request) {
	l.drop(r.id)
	if !r.whole || len(r.body) > l.most {
		return
	}
	for l.size+len(r.body) > l.most {
		l.drop(l.line[0])
	}
	if l.all == nil {
		l.all = map[string][]byte{}
	}
	l.all[r.id] = r.body
	l.line = append(l.line, r.id)
	l.size += len(r.body)
}

func (l *lastingBodies) drop(id string) {
	if b, ok := l.all[id]; ok {
		l.size -= len(b)
		delete(l.all, id)
		l.line = slices.DeleteFunc(l.line, func(s string) bool { return s == id })
	}
}

// last has bodies kept from now on, most bytes in all; 0: no more.
func (n *network) last(most int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.lasting.on = most != 0
	n.lasting.most = max(n.lasting.most, most)
}

func (n *network) keepLonger(c *Call) (any, error) {
	var in struct {
		Most int `json:"maxTotalBufferSize"`
		One  int `json:"maxResourceBufferSize"` // which Chromium has no use for either
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n.last(in.Most)
	n.mu.Lock()
	n.lasting.only = in.Most > 0
	n.mu.Unlock()
	return nil, nil
}

func (n *network) lastingOf(c *Call) (body []byte, ok bool, err error) {
	var in struct {
		RequestID string `json:"requestId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, false, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	body, ok = n.lasting.all[in.RequestID]
	return body, ok, nil
}

// shows forgets the requests of the page that was there before p.
func (n *network) shows(p *content.Page) {
	if p == nil {
		return
	}
	is := n.s.LoaderID()
	n.mu.Lock()
	defer n.mu.Unlock()
	if is == n.page {
		return
	}
	n.page = is
	if n.stop != nil {
		n.s.Event("Network.policyUpdated", map[string]any{})
	}
	n.release(func(r *request) bool { return !n.soon(r) })
	first := n.open[is]
	for id, r := range n.open {
		if first == nil && r.sent.Document == is || first != nil && !r.sent.At.Before(first.sent.At) {
			continue
		}
		if r.gone = true; r.ended { // else its end is still told
			delete(n.open, id)
		}
	}
	n.kept = slices.DeleteFunc(n.kept, func(r *request) bool { return r.gone })
	n.size = 0
	for i, r := range n.kept {
		if !slices.Contains(n.kept[:i], r) {
			n.size += r.held()
		}
	}
}
