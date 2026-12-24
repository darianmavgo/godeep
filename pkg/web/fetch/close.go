package fetch

import (
	"context"
	"io"
	"net"
	"sync"
)

// openConns are the TCP connections of a Fetcher, so that Close can end them.
type openConns struct {
	mu     sync.Mutex
	open   map[*openConn]struct{}
	closed bool
}

type openConn struct {
	net.Conn
	of *openConns
	to string // "host:port"
}

func (c *openConn) Close() error {
	c.of.mu.Lock()
	delete(c.of.open, c)
	c.of.mu.Unlock()
	return c.Conn.Close()
}

type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

func (o *openConns) dial(dial dialFunc) dialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		c := &openConn{Conn: conn, of: o, to: addr}
		o.mu.Lock()
		closed := o.closed
		if !closed {
			if o.open == nil {
				o.open = map[*openConn]struct{}{}
			}
			o.open[c] = struct{}{}
		}
		o.mu.Unlock()
		if closed {
			_ = conn.Close()
			return nil, net.ErrClosed
		}
		return c, nil
	}
}

// has reports whether a connection to addr is open.
func (o *openConns) has(addr string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	for c := range o.open {
		if c.to == addr {
			return true
		}
	}
	return false
}

// Close ends every connection f opened, in use or idle. f can't fetch from
// the network afterwards.
func (f *Fetcher) Close() {
	if f == nil {
		return
	}
	f.conns.mu.Lock()
	open := f.conns.open
	f.conns.open, f.conns.closed = nil, true
	f.conns.mu.Unlock()
	for c := range open {
		_ = c.Conn.Close()
	}
	f.quic.close()
	if t, ok := f.http3Transport().(io.Closer); ok {
		_ = t.Close()
	}
}
