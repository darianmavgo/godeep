package quic

import (
	"sync"

	"github.com/quic-go/quic-go/internal/protocol"
)

// This file is godeep's.

// generation is what a client's streams tell their connection, until the
// server refuses 0-RTT. The streams of before then have the numbers of those
// that come after: upstream, a program that gives up a refused stream resets
// the new one.
type generation struct {
	to streamSender

	mu   sync.RWMutex
	over bool
}

func (g *generation) end() {
	g.mu.Lock()
	g.over = true
	g.mu.Unlock()
}

func (g *generation) tell(f func(streamSender)) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if !g.over {
		f(g.to)
	}
}

func (g *generation) onHasConnectionData() { g.tell(streamSender.onHasConnectionData) }

func (g *generation) onHasStreamData(id protocol.StreamID, s *SendStream) {
	g.tell(func(to streamSender) { to.onHasStreamData(id, s) })
}

func (g *generation) onHasStreamControlFrame(id protocol.StreamID, s streamControlFrameGetter) {
	g.tell(func(to streamSender) { to.onHasStreamControlFrame(id, s) })
}

func (g *generation) onStreamCompleted(id protocol.StreamID) {
	g.tell(func(to streamSender) { to.onStreamCompleted(id) })
}
