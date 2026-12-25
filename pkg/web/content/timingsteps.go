package content

import (
	"context"
	"net/http/httptrace"
	"sync"
	"time"
)

// steps notes when each part of a request happens, for Resource Timing and
// Navigation Timing. Its hooks run on any goroutine.
type steps struct {
	blocking bool // the first painting waits for it

	mu   sync.Mutex
	hops []hop // one for each address that it was led to
}

// hop is one request to one address; a time is zero if there was no such step.
type hop struct {
	from                                          time.Time // when a redirect led here
	dns, dnsEnd, dial, tls, dialed, sent, answers time.Time
}

// watch gives the context of the request that s is about.
func (s *steps) watch(ctx context.Context) context.Context {
	note := func(set func(h *hop, now time.Time)) {
		now := time.Now()
		s.mu.Lock()
		defer s.mu.Unlock()
		if n := len(s.hops); n == 0 {
			s.hops = append(s.hops, hop{})
		} else if !s.hops[n-1].answers.IsZero() {
			s.hops = append(s.hops, hop{from: now})
		}
		set(&s.hops[len(s.hops)-1], now)
	}
	first := func(t *time.Time, now time.Time) {
		if t.IsZero() {
			*t = now
		}
	}
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GetConn:           func(string) { note(func(*hop, time.Time) {}) },
		DNSStart:          func(httptrace.DNSStartInfo) { note(func(h *hop, now time.Time) { first(&h.dns, now) }) },
		DNSDone:           func(httptrace.DNSDoneInfo) { note(func(h *hop, now time.Time) { first(&h.dnsEnd, now) }) },
		ConnectStart:      func(string, string) { note(func(h *hop, now time.Time) { first(&h.dial, now) }) },
		TLSHandshakeStart: func() { note(func(h *hop, now time.Time) { first(&h.tls, now) }) },
		GotConn: func(c httptrace.GotConnInfo) {
			note(func(h *hop, now time.Time) {
				if c.Reused { // whatever was begun for it goes to others
					h.dns, h.dnsEnd, h.dial, h.tls = time.Time{}, time.Time{}, time.Time{}, time.Time{}
				} else if !h.dial.IsZero() {
					h.dialed = now
				}
			})
		},
		WroteHeaders: func() { note(func(h *hop, now time.Time) { first(&h.sent, now) }) },
		GotFirstResponseByte: func() {
			now := time.Now()
			s.mu.Lock()
			defer s.mu.Unlock()
			if n := len(s.hops); n > 0 {
				first(&s.hops[n-1].answers, now)
			}
		},
	})
}

// of is the request that was answered: the last one if there were redirects.
func (s *steps) of(redirected bool) hop {
	if s == nil {
		return hop{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch n := len(s.hops); {
	case n == 0:
		return hop{}
	case redirected:
		return s.hops[n-1]
	}
	h := s.hops[0]
	h.from = time.Time{}
	return h
}

// tell puts the times into facts, for addResourceTiming.
func (h hop) tell(facts map[string]any, at func(time.Time) float64) {
	for _, v := range []struct {
		name string
		at   time.Time
	}{{"turned", h.from}, {"dns", h.dns}, {"dnsEnd", h.dnsEnd}, {"dial", h.dial}, {"tls", h.tls}, {"dialed", h.dialed}, {"sent", h.sent}, {"answers", h.answers}} {
		if !v.at.IsZero() {
			facts[v.name] = at(v.at)
		}
	}
}

// stepsOf adds the times of s to facts of a request that a script made. It runs
// on any goroutine.
func (p *Page) stepsOf(s *steps, facts map[string]any) map[string]any {
	rt := p.Runtime
	if rt == nil {
		return facts
	}
	if _, ok := rt.At(time.Now()); ok {
		s.of(facts["redirected"] == true).tell(facts, func(t time.Time) float64 { ms, _ := rt.At(t); return ms })
	}
	return facts
}

// tellRequest adds to v what is known by now of the request for the document.
func (p *Page) tellRequest(a *arrived, v map[string]any) {
	if a.in == nil {
		return
	}
	if _, ok := p.Runtime.At(a.begun); !ok {
		return
	}
	at := func(t time.Time) float64 {
		if t.IsZero() {
			return 0
		}
		ms, _ := p.Runtime.At(t)
		return max(ms, 0.1)
	}
	head, ended, size := a.in.facts()
	a.steps.mu.Lock()
	hops := append([]hop(nil), a.steps.hops...)
	a.steps.mu.Unlock()
	times := map[string]any{"end": at(ended)}
	if n := len(hops); n > 0 {
		hops[n-1].tell(times, at)
	}
	times["crossed"] = a.crossed || a.redirects == 0 // nobody has looked where it led
	if head != nil {
		if a.status == 0 && head.StatusCode != 0 {
			v["responseStatus"] = head.StatusCode
		}
		v["nextHopProtocol"] = head.Protocol
		wire := size
		if head.Header.Get("Content-Encoding") != "" && head.WireBytes > 0 {
			wire = head.WireBytes
		}
		if !ended.IsZero() {
			v["encodedBodySize"], v["decodedBodySize"] = wire, size
			if v["transferSize"] = wire + 300; head.FromCache {
				v["transferSize"], v["deliveryType"], v["nextHopProtocol"] = 0, "cache", ""
			}
		}
	}
	v["times"] = times
}
