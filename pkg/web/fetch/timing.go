package fetch

import (
	"context"
	"crypto/tls"
	"net"
	"net/http/httptrace"
	"sync"
	"time"

	"godeep/board/clock"
	"github.com/darianmavgo/gomium/web/wire"
)

// Timing is when the parts of one request happened, a redirect's being another one,
// and over which connection it went (net::LoadTimingInfo). A time is zero if there
// was no such part: those of the connection are, if it was there before.
type Timing struct {
	Start         time.Time
	DNS, DNSEnd   time.Time
	Dial, Dialed  time.Time // with TLS
	TLS, TLSEnd   time.Time
	Send, Sent    time.Time
	Head, HeadEnd time.Time
	Reused        bool
	Connection    int64  // which one, from 1; 0 for none
	Remote        string // the server's address and port
	Worker        WorkerTimes

	over net.Conn
	got  *wire.Got
}

// timed notes the times of what a watched request sends.
type timed struct {
	conns *numbers

	mu  sync.Mutex
	now *Timing
}

func (t *timed) starts(at time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.now = &Timing{Start: at}
}

// done is the timing of the request whose answer has just come.
func (t *timed) done() *Timing {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.now == nil {
		return nil
	}
	c := *t.now
	c.HeadEnd = clock.Now()
	if c.Head.IsZero() {
		c.Head = c.HeadEnd
	}
	if c.Send.IsZero() { // over what tells nothing
		c.Send = c.Start
	}
	if c.Sent.IsZero() {
		c.Sent = c.Send
	}
	return &c
}

// keptTiming is of an answer that needed no request.
func keptTiming(start time.Time) *Timing {
	now := clock.Now()
	return &Timing{Start: start, Send: start, Sent: start, Head: now, HeadEnd: now}
}

// trace is ctx with hooks that only look: nothing is sent otherwise for them.
func (t *timed) trace(ctx context.Context) context.Context {
	note := func(set func(h *Timing, now time.Time)) {
		now := clock.Now()
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.now != nil {
			set(t.now, now)
		}
	}
	// The connection's parts count until there is one: a dial that another has
	// overtaken goes on for later requests.
	part := func(of func(h *Timing) *time.Time) {
		note(func(h *Timing, now time.Time) {
			if at := of(h); h.Send.IsZero() && at.IsZero() {
				*at = now
			}
		})
	}
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GetConn: func(string) { // also when it is sent again
			note(func(h *Timing, _ time.Time) { *h = Timing{Start: h.Start} })
		},
		DNSStart:          func(httptrace.DNSStartInfo) { part(func(h *Timing) *time.Time { return &h.DNS }) },
		DNSDone:           func(httptrace.DNSDoneInfo) { part(func(h *Timing) *time.Time { return &h.DNSEnd }) },
		ConnectStart:      func(string, string) { part(func(h *Timing) *time.Time { return &h.Dial }) },
		TLSHandshakeStart: func() { part(func(h *Timing) *time.Time { return &h.TLS }) },
		TLSHandshakeDone:  func(tls.ConnectionState, error) { part(func(h *Timing) *time.Time { return &h.TLSEnd }) },
		GotConn: func(c httptrace.GotConnInfo) {
			got := c.Conn
			id, remote := t.conns.of(c.Conn, !c.Reused && !c.WasIdle)
			note(func(h *Timing, now time.Time) {
				h.Reused, h.Connection, h.Remote, h.Send = c.Reused || c.WasIdle, id, remote, now
				h.over = got
				if h.Reused || h.Dial.IsZero() { // whatever was begun for it goes to others
					h.DNS, h.DNSEnd, h.Dial, h.TLS, h.TLSEnd = time.Time{}, time.Time{}, time.Time{}, time.Time{}, time.Time{}
					return
				}
				if h.DNS.IsZero() || h.DNSEnd.IsZero() { // an address, or a name known already
					h.DNS, h.DNSEnd = h.Dial, h.Dial
				}
				h.Dial, h.Dialed = h.DNSEnd, now
			})
		},
		WroteHeaderField: func(string, []string) {
			note(func(h *Timing, _ time.Time) {
				if h.over != nil && h.got == nil {
					h.got = wire.Expect(h.over)
				}
			})
		},
		WroteHeaders: func() { note(func(h *Timing, now time.Time) { h.Sent = now }) },
		WroteRequest: func(httptrace.WroteRequestInfo) {
			note(func(h *Timing, now time.Time) {
				if h.Head.IsZero() {
					h.Sent = now
				}
			})
		},
		GotFirstResponseByte: func() {
			note(func(h *Timing, now time.Time) {
				h.Head = now
				if h.got == nil {
					h.got = wire.GotOver(h.over)
				}
				h.over = nil
			})
		},
	})
}

// numbers gives each connection a number, as in Chromium's network log.
type numbers struct {
	mu   sync.Mutex
	last int64
	ids  map[string]int64 // by both ends: a port is used again only after its connection
}

func (c *numbers) of(conn net.Conn, fresh bool) (id int64, remote string) {
	if conn == nil || conn.RemoteAddr() == nil || conn.LocalAddr() == nil {
		return 0, ""
	}
	remote = conn.RemoteAddr().String()
	key := conn.LocalAddr().String() + " " + remote
	c.mu.Lock()
	defer c.mu.Unlock()
	if id = c.ids[key]; id == 0 || fresh {
		c.last++
		id = c.last
		if len(c.ids) >= 4096 {
			c.ids = nil // only those still open get another number
		}
		if c.ids == nil {
			c.ids = map[string]int64{}
		}
		c.ids[key] = id
	}
	return id, remote
}
