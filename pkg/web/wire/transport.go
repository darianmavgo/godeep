package wire

import (
	"cmp"
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptrace"
	"time"
)

// Use has t send its requests as Chromium does. Names and certificates of
// servers are checked as t.TLSClientConfig says, which is Go's own strict
// default if it is nil. Requests over https that go through a proxy
// keep Go's form: there net/http makes the TLS connection itself.
func Use(t *http.Transport, s Settings) {
	s.Configure(t)
	dial := t.DialContext
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return HTTP1(c, s), nil
	}
	t.DialTLSContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		c, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		conf := &tls.Config{}
		if t.TLSClientConfig != nil {
			conf = t.TLSClientConfig.Clone()
		}
		if conf.ServerName == "" {
			conf.ServerName = host
		}
		conf.NextProtos = []string{"h2", "http/1.1"}
		ctx, cancel := context.WithTimeout(ctx, cmp.Or(t.TLSHandshakeTimeout, 30*time.Second))
		defer cancel()
		trace := httptrace.ContextClientTrace(ctx)
		if trace != nil && trace.TLSHandshakeStart != nil {
			trace.TLSHandshakeStart()
		}
		secure, state, _, err := s.Secure(ctx, c, conf)
		if trace != nil && trace.TLSHandshakeDone != nil {
			trace.TLSHandshakeDone(state, err)
		}
		if err != nil {
			_ = c.Close()
			return nil, err
		}
		if state.NegotiatedProtocol == "h2" {
			return known{HTTP2(secure, s), state}, nil
		}
		return known{HTTP1(secure, s), state}, nil
	}
}

// known is a connection whose handshake is done; net/http asks for its state.
type known struct {
	net.Conn
	state tls.ConnectionState
}

func (k known) ConnectionState() tls.ConnectionState { return k.state }
