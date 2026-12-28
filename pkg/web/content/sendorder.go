package content

import (
	"context"
	"net/http/httptrace"
	"sync"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
)

// Chromium asks for the files of a document in the order in which its look ahead
// finds them, and lets those that matter less wait for the others
// (ResourceLoadScheduler). Here each download has a goroutine, so that they would
// go out in any order: a turn has one wait until those before it are on their way.

// turnWait is how long a request waits for those before it at most.
const turnWait = 50 * time.Millisecond

// turn is the place of a request among those of its document.
type turn struct {
	before *turn
	sent   chan struct{} // closed when the request is on its way, or came to nothing
	gone   func()        // closes it
	unused chan struct{} // closed if nobody took the turn
}

// queued is an element whose file is about to be asked for.
type queued struct {
	n     *dom.Node
	start func()
}

// lineUp gives the elements of q, which are in the order of the document, their
// turns, for from to take, until endLine. Only the page's goroutine uses the turns.
func (p *Page) lineUp(q []queued) {
	p.turns = make(map[*dom.Node]*turn, len(q))
	var last *turn
	add := func(n *dom.Node, inLine bool) {
		if p.turns[n] != nil {
			return
		}
		t := &turn{before: last, sent: make(chan struct{}), unused: make(chan struct{})}
		t.gone = sync.OnceFunc(func() { close(t.sent) })
		if inLine {
			last = t
		}
		p.turns[n] = t
	}
	var rest []*dom.Node
	for _, e := range q {
		if p.matters(e.n) {
			add(e.n, true)
		} else {
			rest = append(rest, e.n)
		}
	}
	for _, n := range rest {
		add(n, !n.IsPicture() && n.Tag != "video") // there may be many, which wait for places
	}
}

// endLine takes the turns that are left out of the line.
func (p *Page) endLine() {
	for _, t := range p.turns {
		close(t.unused)
	}
	p.turns = nil
}

// matters reports whether the file of n has at least the priority medium.
func (p *Page) matters(n *dom.Node) bool {
	switch p.priorityOf(n) {
	case "script_deferred", "style_unused":
		return false
	case "":
		picture := n.IsPicture() || n.Tag == "video" || n.Tag == "link" && hasWord(n.Get("rel"), "preload") && n.Get("as") == "image"
		return !picture
	}
	return true
}

// wait returns when the requests before are on their way, and ctx for the
// request, which tells when it is.
func (t *turn) wait(ctx context.Context) context.Context {
	if t == nil {
		return ctx
	}
	late := time.NewTimer(turnWait)
	defer late.Stop()
	for b := t.before; b != nil; {
		select {
		case <-b.unused:
			b = b.before
			continue
		case <-b.sent:
		case <-late.C:
		case <-ctx.Done():
		}
		break
	}
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		// Another connection takes its own time, and others don't wait for it.
		DNSStart:     func(httptrace.DNSStartInfo) { t.gone() },
		ConnectStart: func(string, string) { t.gone() },
		WroteHeaders: t.gone,
	})
}

func (t *turn) end() {
	if t != nil {
		t.gone()
	}
}
