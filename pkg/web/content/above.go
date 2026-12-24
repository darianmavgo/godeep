package content

import (
	"slices"
	"strings"
	"weak"

	"godeep/pkg/web/js"
)

// outside is a page around a frame, as the frame knows it. The page may run on
// another goroutine.
type outside struct {
	page   *Page
	rt     *js.Runtime
	dom    *js.DOM
	origin string
}

// forOrigin reports whether a message from a page of origin from that is for to,
// "*", "/" or an origin, may go to a page of origin at.
func forOrigin(to, from, at string) bool {
	if to == "/" {
		to = from
	}
	return to == "*" || to != "null" && strings.EqualFold(to, at)
}

func (p *Page) toldOrigin() string {
	if p.opaque || p.origin == "" {
		return "null"
	}
	return p.origin
}

// tellAbove gives a script's message to the page n levels around p. Its parent,
// at level 1, has parentPostMessage.
func (p *Page) tellAbove(n int, data, to string) {
	if n < 2 || n > len(p.outsides) {
		return
	}
	q, from, me := p.outsides[n-1], p.toldOrigin(), weak.Make(p)
	if q.rt == nil || !forOrigin(to, from, q.origin) {
		return
	}
	q.rt.PostAll(func() {
		id := slices.Index(q.page.inner, me)
		if id < 0 {
			id = len(q.page.inner)
			q.page.inner = append(q.page.inner, me)
		}
		_, _ = q.rt.Call("__deliverFarMessage", data, from, id)
	})
}

// tellBelow answers the page that p.inner has at id.
func (p *Page) tellBelow(id int, data, to string) {
	if id < 0 || id >= len(p.inner) {
		return
	}
	q, from := p.inner[id].Value(), p.toldOrigin()
	if q == nil || q.Runtime == nil || !forOrigin(to, from, q.toldOrigin()) {
		return
	}
	level := 1 + slices.IndexFunc(q.outsides, func(o outside) bool { return o.page == p })
	rt := q.Runtime
	rt.PostAll(func() { _, _ = rt.Call("__deliverWindowMessage", data, from, -level) })
}
