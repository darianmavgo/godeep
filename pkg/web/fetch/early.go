package fetch

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// earlyConns are connections that <link rel=preconnect> opened and no request
// has used. Nothing is sent on them: the TLS handshake is the first request's,
// where Chromium does it ahead too.
type earlyConns struct {
	mu   sync.Mutex
	dial dialFunc
	at   map[string]*earlyConn // by "host:port"
}

type earlyConn struct {
	come chan struct{} // closed when conn is there, or won't be
	conn net.Conn
}

// earlyWait is how long an unused connection stays. Servers end one on which
// nothing comes too, some after 10 s.
const earlyWait = 8 * time.Second

// use has e open its connections with dial, and returns the dial function that
// takes one of e's before it opens another.
func (e *earlyConns) use(dial dialFunc) dialFunc {
	e.mu.Lock()
	e.dial = dial
	e.mu.Unlock()
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if c := e.take(addr); c != nil {
			select {
			case <-c.come:
				if c.conn != nil {
					return c.conn, nil
				}
			case <-ctx.Done():
				e.mu.Lock()
				if e.at[addr] == nil {
					e.at[addr] = c // for another request, or to be closed
				}
				e.mu.Unlock()
				return nil, ctx.Err()
			}
		}
		return dial(ctx, network, addr)
	}
}

func (e *earlyConns) take(addr string) *earlyConn {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.at[addr]
	delete(e.at, addr)
	return c
}

// open opens a connection to addr, unless one is waiting. A connection that
// allowed refuses is closed.
func (e *earlyConns) open(ctx context.Context, addr string, allowed func(net.Conn) bool) {
	e.mu.Lock()
	if e.at[addr] != nil || e.dial == nil {
		e.mu.Unlock()
		return
	}
	c, dial := &earlyConn{come: make(chan struct{})}, e.dial
	if e.at == nil {
		e.at = map[string]*earlyConn{}
	}
	e.at[addr] = c
	e.mu.Unlock()

	conn, err := dial(ctx, "tcp", addr)
	if err == nil && !allowed(conn) {
		_ = conn.Close()
		conn = nil
	}
	drop := func() bool { // reports whether nobody had taken it
		e.mu.Lock()
		defer e.mu.Unlock()
		mine := e.at[addr] == c
		if mine {
			delete(e.at, addr)
		}
		return mine
	}
	if err != nil || conn == nil {
		drop()
		close(c.come)
		return
	}
	c.conn = conn
	close(c.come)
	time.AfterFunc(earlyWait, func() {
		if drop() {
			_ = conn.Close()
		}
	})
}

// Preconnect opens connections to the servers of rawURLs, as for
// <link rel=preconnect>, and sends nothing. ctx is as for a request of the
// page. Safe to call concurrently; a server gets one at most once per
// preconnectCooldown, and none while another connection to it is open.
func (f *Fetcher) Preconnect(ctx context.Context, rawURLs []string, spawn func(func(context.Context))) {
	if f == nil || len(rawURLs) == 0 {
		return
	}
	f.client() // f.early has its dial function then
	now := time.Now()
	var todo []*url.URL
	f.preconnMu.Lock()
	if f.preconnSeen == nil {
		f.preconnSeen = make(map[string]time.Time, 16)
	}
	for _, raw := range rawURLs {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || SafePort(u) != nil {
			continue
		}
		origin := u.Scheme + "://" + u.Host
		if exp, ok := f.preconnSeen[origin]; ok && now.Before(exp) {
			continue
		}
		f.preconnSeen[origin] = now.Add(preconnectCooldown)
		todo = append(todo, &url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/"})
		if len(todo) >= 6 {
			break
		}
	}
	f.preconnMu.Unlock()

	for _, u := range todo {
		addr := net.JoinHostPort(u.Hostname(), effectivePort(u))
		if proxy, err := http.ProxyFromEnvironment(&http.Request{URL: u}); proxy != nil || err != nil || f.conns.has(addr) {
			continue
		}
		run := func(context.Context) {
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			f.early.open(ctx, addr, func(c net.Conn) bool { return remoteSpace(c) == "" || !f.heldBack(ctx, u) })
		}
		if spawn != nil {
			spawn(run)
		} else {
			go run(ctx)
		}
	}
}
