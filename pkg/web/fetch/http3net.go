package fetch

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/quic-go/quic-go"

	"github.com/darianmavgo/gomium/web/mode"
)

// QUIC goes the way of other connections: over Dial, which is the network that
// the program was given. Each connection has a socket of its own that hears only
// the server, as in Chromium (net/quic/quic_session_pool.cc, ConnectAndConfigureSocket).

// peerSocket is a socket with one peer as what quic-go wants: one for all.
type peerSocket struct{ net.Conn }

func (c peerSocket) ReadFrom(b []byte) (int, net.Addr, error) {
	n, err := c.Read(b)
	return n, c.RemoteAddr(), err
}

func (c peerSocket) WriteTo(b []byte, _ net.Addr) (int, error) { return c.Write(b) }

// SetReadBuffer has the system keep more of what comes, if it can.
func (c peerSocket) SetReadBuffer(n int) error {
	if s, ok := c.Conn.(interface{ SetReadBuffer(int) error }); ok {
		return s.SetReadBuffer(n)
	}
	return nil // quic-go would write to the log, and goes on all the same
}

// SetWriteBuffer is the same for what goes.
func (c peerSocket) SetWriteBuffer(n int) error {
	if s, ok := c.Conn.(interface{ SetWriteBuffer(int) error }); ok {
		return s.SetWriteBuffer(n)
	}
	return nil // quic-go would write to the log, and goes on all the same
}

// openQUIC begins a connection to addr. Without local it is only for public
// addresses: over TCP it is known who may go to others.
func (f *Fetcher) openQUIC(ctx context.Context, addr string, tc *tls.Config, qc *quic.Config, local bool) (*quic.Conn, error) {
	dial := f.Dial
	if dial == nil {
		dial = new(net.Dialer).DialContext
	}
	c, err := dial(ctx, "udp", addr)
	if err != nil {
		return nil, err
	}
	peer, ok := c.RemoteAddr().(*net.UDPAddr)
	if !ok {
		_ = c.Close()
		return nil, errors.New("fetch: the network has no UDP")
	}
	if space := hostSpace(peer.IP.String()); space != "" && !local {
		_ = c.Close()
		return nil, &errLocalAddress{space}
	}
	f.clientMu.Lock()
	h3TLS := f.h3TLS
	f.clientMu.Unlock()
	if qc = qc.Clone(); h3TLS != nil {
		qc.TLSClient = h3TLS(addr)
	}
	// Not over a quic.Transport: with a socket of its own the connection has no
	// name for itself in packets, as in Chromium.
	conn, err := quic.DialEarly(ctx, peerSocket{c}, peer, tc, qc)
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	context.AfterFunc(conn.Context(), func() { _ = c.Close() })
	return conn, nil
}

// mostAlternatives is ServerInfoMap's kMaxServerInfoEntries.
const mostAlternatives = 500

// put is for who has c.mu.
func (c *altSvcCache) put(origin string, rec altSvcRecord) {
	c.records[origin] = rec
	if len(c.records) <= mostAlternatives {
		return
	}
	first := ""
	for k, r := range c.records {
		if k != origin && (first == "" || r.expires.Before(c.records[first].expires)) {
			first = k
		}
	}
	delete(c.records, first)
}

func (c *altSvcCache) changed() {
	if tell := c.tell.Load(); tell != nil {
		(*tell)()
	}
}

// Alternative is that a server has HTTP/3, as Chromium keeps it for the next
// start (net/http/http_server_properties_manager.cc).
type Alternative struct {
	Origin string    `json:"origin"` // host, with a port that isn't 443
	Port   string    `json:"port"`
	Until  time.Time `json:"until"`
	Broken time.Time `json:"broken,omitzero"` // not tried before then
	Failed int       `json:"failed,omitempty"`
}

// KeepAlternatives begins with those that are known from before, and has changed
// called, from any goroutine, when Alternatives has something new.
func (f *Fetcher) KeepAlternatives(known []Alternative, changed func()) {
	c, now := f.altSvcStore(), f.now()
	c.mu.Lock()
	for _, a := range known {
		if _, newer := c.records[a.Origin]; newer || a.Origin == "" || a.Failed < 0 || !a.Until.After(now) && !a.Broken.After(now) {
			continue
		}
		c.put(strings.ToLower(a.Origin), altSvcRecord{entry: AltSvcEntry{Proto: "h3", Port: a.Port}, expires: a.Until, failUntil: a.Broken, failed: a.Failed})
	}
	c.mu.Unlock()
	c.tell.Store(&changed)
}

// Alternatives are the servers known to have HTTP/3, or to fail with it.
func (f *Fetcher) Alternatives() []Alternative {
	c, now := f.altSvcStore(), f.now()
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := []Alternative{}
	for origin, r := range c.records {
		if r.expires.After(now) || r.failUntil.After(now) {
			out = append(out, Alternative{Origin: origin, Port: r.entry.Port, Until: r.expires, Broken: r.failUntil, Failed: r.failed})
		}
	}
	slices.SortFunc(out, func(a, b Alternative) int { return strings.Compare(a.Origin, b.Origin) })
	return out
}

// forgetAlternatives forgets them all, whatever the time that is cleared.
func (f *Fetcher) forgetAlternatives() {
	c := f.altSvcStore()
	c.mu.Lock()
	clear(c.records)
	c.mu.Unlock()
	c.changed()
}

// quicConfig is what a connection tells the server of itself, from the mode.
// The windows are Chromium's from the start; it lets them grow, too.
func quicConfig(m *mode.Mode) *quic.Config {
	stream, all := uint64(m.Int("http3.stream_window")), uint64(m.Int("http3.connection_window"))
	return &quic.Config{
		HandshakeIdleTimeout:           quicHandshake,
		MaxIdleTimeout:                 time.Duration(m.Int("http3.idle_seconds")) * time.Second,
		InitialStreamReceiveWindow:     stream,
		MaxStreamReceiveWindow:         max(stream, 16<<20), // kStreamReceiveWindowLimit
		InitialConnectionReceiveWindow: all,
		MaxConnectionReceiveWindow:     max(all, 24<<20),                         // kSessionReceiveWindowLimit
		MaxIncomingStreams:             int64(m.Int("http3.server_streams")) - 3, // none is right, see quicTo
		MaxIncomingUniStreams:          int64(m.Int("http3.server_streams")),
		InitialPacketSize:              1250, // kDefaultMaxPacketSize
	}
}
