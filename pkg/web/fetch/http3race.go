package fetch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

// A server that says with Alt-Svc that it has HTTP/3 gets requests that way
// when there is a connection. Until there is one, requests go over TCP while
// it is made, as Chromium does it (net/http/http_stream_factory_job_controller.cc
// and QuicSessionPool::GetTimeDelayForWaitingJob):
//
//   - with an HTTP/2 connection open, or if QUIC hasn't worked yet since the
//     start, or has just failed there, they don't wait for it;
//   - otherwise they give it 1.5 round trips, or 300 ms if those aren't known;
//   - then the connection that is there first has the request.

// quicSession is a connection for HTTP/3 to one server, from the moment when
// it is begun.
type quicSession struct {
	ready context.Context // ends when the handshake has, well or badly
	conn  *quic.Conn
	h3    *http3.ClientConn
	err   error
}

// usable reports whether requests can go over s now.
func (s *quicSession) usable() bool {
	return s != nil && s.ready.Err() != nil && s.err == nil && s.conn.Context().Err() == nil
}

// quicPool are the sessions by origin.
type quicPool struct {
	mu       sync.Mutex
	sessions map[string]*quicSession
	srtt     map[string]time.Duration
	http2    map[string]time.Time // when HTTP/2 was last answered there
	unsure   map[string]bool      // the handshake failed, and nothing has come over TCP since
	worked   bool                 // on this network
	closed   bool
}

func originHost(u *url.URL) string { return strings.ToLower(u.Host) }

const (
	quicHandshake   = 5 * time.Second // kInitialIdleTimeoutSecs
	quicDefaultWait = 300 * time.Millisecond
	quicLongestWait = 3 * time.Second
)

// quicTo is the session for u, which is begun if there is none.
func (f *Fetcher) quicTo(u *url.URL) *quicSession {
	p, key := &f.quic, originHost(u)
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.sessions[key]
	if p.closed || s.usable() || s != nil && s.ready.Err() == nil {
		return s
	}
	t, ok := f.http3Transport().(*http3.Transport)
	if !ok {
		return nil
	}
	ready, done := context.WithCancel(context.Background())
	s = &quicSession{ready: ready}
	if p.sessions == nil {
		p.sessions = map[string]*quicSession{}
	}
	p.sessions[key] = s
	host, addr := u.Hostname(), net.JoinHostPort(u.Hostname(), effectivePort(u))
	at := *u
	go func() {
		defer done()
		conn, err := dialQUIC(t, host, addr)
		p.mu.Lock()
		if err == nil && p.closed {
			_ = conn.CloseWithError(0, "")
			err = net.ErrClosed
		}
		if s.err = err; err == nil {
			s.conn, s.h3 = conn, t.NewClientConn(conn)
			go func() { // servers begin no streams for both directions, RFC 9114 6.1
				if _, err := conn.AcceptStream(context.Background()); err == nil {
					_ = conn.CloseWithError(quic.ApplicationErrorCode(http3.ErrCodeStreamCreationError), "")
				}
			}()
			p.worked = true
			delete(p.unsure, key)
		} else {
			if p.unsure == nil {
				p.unsure = map[string]bool{}
			}
			p.unsure[key] = true
		}
		seen := p.http2[key]
		p.mu.Unlock()
		if err != nil && f.now().Sub(seen) < quicHandshake+time.Second {
			f.answeredByTCP(&at, 0) // the server is there, so it is QUIC that fails
		}
	}()
	return s
}

func dialQUIC(t *http3.Transport, host, addr string) (*quic.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*quicHandshake)
	defer cancel()
	tc := t.TLSClientConfig.Clone()
	tc.ServerName, tc.NextProtos = host, []string{http3.NextProtoH3}
	qc := t.QUICConfig.Clone()
	if t.Dial == nil {
		return quic.DialAddr(ctx, addr, tc, qc)
	}
	conn, err := t.Dial(ctx, addr, tc, qc)
	if err != nil {
		return nil, err
	}
	select {
	case <-conn.HandshakeComplete():
		return conn, nil
	case <-conn.Context().Done():
		return nil, context.Cause(conn.Context())
	case <-ctx.Done():
		_ = conn.CloseWithError(0, "")
		return nil, ctx.Err()
	}
}

// answeredByTCP notes that the server at u answers over HTTP/major. If QUIC
// failed there, it isn't tried again for a while.
func (f *Fetcher) answeredByTCP(u *url.URL, major int) {
	p, key := &f.quic, originHost(u)
	p.mu.Lock()
	failed := p.unsure[key]
	delete(p.unsure, key)
	if major == 2 {
		if p.http2 == nil {
			p.http2 = map[string]time.Time{}
		}
		p.http2[key] = f.now()
	}
	p.mu.Unlock()
	if failed {
		f.markH3Failed(u)
	}
}

// waitForQUIC is how long a request to u waits for a connection that is being
// made before it tries TCP.
func (f *Fetcher) waitForQUIC(u *url.URL) time.Duration {
	key := originHost(u)
	f.clientMu.Lock()
	known := f.altSvc
	f.clientMu.Unlock()
	if known != nil {
		known.mu.RLock()
		failed := known.records[key].failed
		known.mu.RUnlock()
		if failed > 0 {
			return 0
		}
	}
	p := &f.quic
	p.mu.Lock()
	defer p.mu.Unlock()
	idle := time.Duration(f.Mode().Int("connection.idle_seconds")) * time.Second
	if last, ok := p.http2[key]; !p.worked || ok && f.now().Sub(last) < idle {
		return 0
	}
	if rtt := p.srtt[key]; rtt > 0 {
		return min(rtt*3/2, quicLongestWait)
	}
	return quicDefaultWait
}

// sendRacing sends r over HTTP/3 if there is a connection for it in time, and
// otherwise over rt.
func (f *Fetcher) sendRacing(rt http.RoundTripper, r *http.Request) (resp *http.Response, usedH3 bool, err error) {
	s := f.quicTo(r.URL)
	if s == nil {
		resp, err = sendAgain(rt, r)
		return resp, false, err
	}
	if !s.usable() && s.ready.Err() == nil {
		if wait := f.waitForQUIC(r.URL); wait > 0 {
			t := time.NewTimer(wait)
			select {
			case <-s.ready.Done():
			case <-t.C:
			case <-r.Context().Done():
			}
			t.Stop()
		}
	}
	if !s.usable() {
		var lost bool
		if resp, lost, err = raceTCP(rt, r, s); !lost {
			return resp, false, err
		}
	}
	// It has a body of its own, so that r's is whole if r is sent after it.
	r3, err := again(r)
	if err != nil {
		return nil, false, err
	}
	resp, err = apart{RoundTripper: s.h3}.RoundTrip(r3)
	if err == nil {
		rtt := s.conn.ConnectionStats().SmoothedRTT
		p, key := &f.quic, originHost(r.URL)
		p.mu.Lock()
		if p.srtt == nil {
			p.srtt = map[string]time.Duration{}
		}
		p.srtt[key] = rtt
		p.mu.Unlock()
		f.h3Worked(r.URL)
		return resp, true, nil
	}
	if r.Context().Err() != nil { // the page has given it up
		return nil, true, err
	}
	f.dropQUIC(r.URL, s)
	if idle := new(quic.IdleTimeoutError); errors.As(err, &idle) { // nothing gets through any more
		f.markH3Failed(r.URL)
	}
	resp, err = sendAgain(rt, r)
	return resp, false, err
}

// raceTCP sends r over rt, unless s is ready before a connection for it is.
// Then nothing was sent, and lost is true.
func raceTCP(rt http.RoundTripper, r *http.Request, s *quicSession) (resp *http.Response, lost bool, err error) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead || s.ready.Err() != nil {
		resp, err = sendAgain(rt, r)
		return resp, false, err
	}
	const tcp, udp = 1, 2
	var won atomic.Int32
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(s.ready, func() {
		if s.err == nil && won.CompareAndSwap(0, udp) {
			cancel()
		}
	})
	defer stop()
	raced := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) {
		if !won.CompareAndSwap(0, tcp) && won.Load() == udp {
			<-ctx.Done() // so that it is seen before anything is sent
		}
	}})
	resp, err = sendAgain(rt, r.WithContext(raced))
	if won.Load() == udp {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, true, nil
	}
	if err != nil || resp.Body == nil || resp.StatusCode == http.StatusSwitchingProtocols {
		if err != nil {
			cancel()
		}
		return resp, false, err
	}
	resp.Request = r
	resp.Body = &endingBody{resp.Body, cancel}
	return resp, false, nil
}

// dropQUIC has the next request to u begin another session than s.
func (f *Fetcher) dropQUIC(u *url.URL, s *quicSession) {
	p, key := &f.quic, originHost(u)
	p.mu.Lock()
	if p.sessions[key] == s {
		delete(p.sessions, key)
	}
	p.mu.Unlock()
}

// close ends all sessions, and lets none begin.
func (p *quicPool) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for _, s := range p.sessions {
		if s.ready.Err() != nil && s.err == nil {
			_ = s.conn.CloseWithError(0, "")
		}
	}
	p.sessions = nil
}
