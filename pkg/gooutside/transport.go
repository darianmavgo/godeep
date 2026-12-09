package gooutside

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
	"godeep/kernel/cap"
)

// SpawnFunc launches a supervised goroutine (such as proc.Proc.Go).
// Returning false signals that the parent process is shutting down.
type SpawnFunc func(fn func(context.Context)) bool

func defaultSpawn(fn func(context.Context)) bool {
	go fn(context.Background())
	return true
}

// Stream is one bidirectional GoOutside stream over any Transport.
type Stream interface {
	io.ReadWriteCloser
	CancelWrite(code uint64)
}

// TailscalePeer describes a peer verified on the local Tailscale tailnet.
type TailscalePeer struct {
	NodeID   string `json:"node_id,omitempty"`
	HostName string `json:"host_name,omitempty"`
	DNSName  string `json:"dns_name,omitempty"`
	IP       string `json:"ip,omitempty"`
	OS       string `json:"os,omitempty"`
	UserID   int64  `json:"user_id,omitempty"`
	SameUser bool   `json:"same_user,omitempty"`
	Online   bool   `json:"online,omitempty"`
}

// PeerInfo describes the authenticated remote peer on a GoOutside Session.
type PeerInfo struct {
	ID        string            `json:"id,omitempty"`
	PubKey    ed25519.PublicKey `json:"-"`
	PubKeyHex string            `json:"pub_key,omitempty"`
	Addr      string            `json:"addr,omitempty"`
	Transport string            `json:"transport,omitempty"`
	Tailscale *TailscalePeer    `json:"tailscale,omitempty"`
}

// HelloInfo is returned by StreamHello to advertise peer identity and capabilities.
type HelloInfo struct {
	ID           string   `json:"id,omitempty"`
	PubKey       string   `json:"pub_key,omitempty"`
	Name         string   `json:"name,omitempty"`
	OS           string   `json:"os,omitempty"`
	Transport    string   `json:"transport,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Transports   []string `json:"transports,omitempty"`
}

// Session abstracts a multiplexed encrypted peer connection across QUIC,
// TLS/TCP ("https"), and future transports (SSH, Bluetooth, raw Wi-Fi).
type Session interface {
	OpenStream(ctx context.Context) (Stream, error)
	AcceptStream(ctx context.Context) (Stream, error)
	RemoteAddr() net.Addr
	LocalAddr() net.Addr
	PeerInfo() PeerInfo
	TransportName() string
	SupportsDatagrams() bool
	SendDatagram(p []byte) error
	ReceiveDatagram(ctx context.Context) ([]byte, error)
	Close() error
}

// Target describes a peer destination for automatic transport selection.
type Target struct {
	Address          string
	Port             int
	TransportHint    string // optional: "usb-quic", "tailscale-quic", "lan-quic", "https"
	OnTailnet        bool
	HTTPFallbackAddr string // optional host:port for TLS/TCP fallback
	ClientConfig     ClientConfig
	// Optional Tailscale metadata lookup used by DialAuto and incoming verification.
	TailscaleLookup func(ip netip.Addr) (TailscalePeer, bool)
	// Optional TailscaleProvider used on embedded-stack OSes (GOOS=godeep) to
	// route QUIC over the in-process Tailscale netstack.
	Tailscale TailscaleProvider
}

// Transport dials a Target and returns an encrypted multiplexed Session.
type Transport interface {
	Name() string
	Score(target Target) int
	Dial(ctx context.Context, target Target) (Session, error)
}

// Router chooses the highest-scoring transport for each Target and falls back
// automatically to lower-priority transports if a dial attempt fails.
type Router struct {
	mu         sync.RWMutex
	transports []Transport
}

// NewRouter constructs a Router pre-populated with any initial transports.
func NewRouter(transports ...Transport) *Router {
	r := &Router{}
	for _, t := range transports {
		if t != nil {
			r.Register(t)
		}
	}
	return r
}

// NewDefaultRouter registers GoOutside's built-in transports:
// usb-quic, tailscale-quic, lan-quic, and https (TLS 1.3 over TCP fallback).
func NewDefaultRouter(netCap cap.Net, spawn SpawnFunc, lookup func(netip.Addr) (TailscalePeer, bool)) *Router {
	return NewDefaultRouterWith(netCap, spawn, lookup, nil)
}

// NewDefaultRouterWith registers GoOutside's built-in transports wired with an
// optional TailscaleProvider for dialing Tailscale peers over tsnet.
func NewDefaultRouterWith(netCap cap.Net, spawn SpawnFunc, lookup func(netip.Addr) (TailscalePeer, bool), ts TailscaleProvider) *Router {
	return NewRouter(
		&QUICTransport{name: "usb-quic", netCap: netCap, tailscaleLookup: lookup, tailscale: ts},
		&QUICTransport{name: "tailscale-quic", netCap: netCap, tailscaleLookup: lookup, tailscale: ts},
		&QUICTransport{name: "lan-quic", netCap: netCap, tailscaleLookup: lookup, tailscale: ts},
		&TLSTransport{netCap: netCap, spawn: spawn, tailscaleLookup: lookup},
	)
}

// Register adds a Transport to the Router.
func (r *Router) Register(t Transport) {
	if t == nil {
		return
	}
	r.mu.Lock()
	r.transports = append(r.transports, t)
	r.mu.Unlock()
}

// Transports returns the names of all registered transports.
func (r *Router) Transports() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.transports))
	for _, t := range r.transports {
		out = append(out, t.Name())
	}
	return out
}

// DialAuto selects the best transport for target, dials with automatic fallback,
// and returns a connected GoOutside Client alongside the chosen transport name.
func (r *Router) DialAuto(ctx context.Context, target Target) (*Client, string, error) {
	r.mu.RLock()
	all := append([]Transport(nil), r.transports...)
	r.mu.RUnlock()

	type candidate struct {
		t     Transport
		score int
	}
	var cands []candidate
	for _, t := range all {
		if target.TransportHint != "" {
			if t.Name() == target.TransportHint {
				cands = append(cands, candidate{t: t, score: 1000})
			}
			continue
		}
		if s := t.Score(target); s > 0 {
			cands = append(cands, candidate{t: t, score: s})
		}
	}
	if len(cands) == 0 {
		return nil, "", fmt.Errorf("gooutside: no transport matches target %q (hint=%q)", target.Address, target.TransportHint)
	}
	sort.SliceStable(cands, func(i, j int) bool {
		return cands[i].score > cands[j].score
	})

	var errs []string
	for i, c := range cands {
		attemptCtx := ctx
		var cancel context.CancelFunc
		if len(cands) > 1 && i < len(cands)-1 {
			if dl, ok := ctx.Deadline(); !ok || time.Until(dl) > 4*time.Second {
				attemptCtx, cancel = context.WithTimeout(ctx, 4*time.Second)
			}
		}
		sess, err := c.t.Dial(attemptCtx, target)
		if cancel != nil {
			cancel()
		}
		if err == nil {
			return &Client{sess: sess}, c.t.Name(), nil
		}
		errs = append(errs, fmt.Sprintf("%s: %v", c.t.Name(), err))
		if ctx.Err() != nil {
			break
		}
	}
	return nil, "", fmt.Errorf("gooutside: dial %s failed (%s)", target.Address, strings.Join(errs, "; "))
}

// --- QUIC Transport & Session ---

type quicStream struct {
	*quic.Stream
}

func (s quicStream) CancelWrite(code uint64) {
	s.Stream.CancelWrite(quic.StreamErrorCode(code))
}

type quicSession struct {
	tr        *quic.Transport
	pc        net.PacketConn
	conn      *quic.Conn
	transport string
	peer      PeerInfo
}

func wrapQUICSession(conn *quic.Conn, tr *quic.Transport, pc net.PacketConn, transportName string, lookup func(netip.Addr) (TailscalePeer, bool)) *quicSession {
	peer := buildPeerInfo(conn.RemoteAddr(), conn.ConnectionState().TLS, transportName, lookup)
	return &quicSession{
		tr:        tr,
		pc:        pc,
		conn:      conn,
		transport: transportName,
		peer:      peer,
	}
}

func buildPeerInfo(remote net.Addr, cs tls.ConnectionState, transportName string, lookup func(netip.Addr) (TailscalePeer, bool)) PeerInfo {
	pi := PeerInfo{
		Transport: transportName,
	}
	if remote != nil {
		pi.Addr = remote.String()
		if host, _, err := net.SplitHostPort(pi.Addr); err == nil {
			if ip, err := netip.ParseAddr(host); err == nil {
				ip = ip.Unmap()
				if isTailscaleAddr(ip) && (pi.Transport == "" || pi.Transport == "quic" || pi.Transport == "lan-quic") {
					pi.Transport = "tailscale-quic"
				}
				if lookup != nil {
					if tp, ok := lookup(ip); ok {
						pi.Tailscale = &tp
					}
				}
			}
		}
	}
	if pub, err := PeerPubKeyFromTLS(cs); err == nil {
		pi.PubKey = pub
		pi.PubKeyHex = fmt.Sprintf("%x", pub)
		pi.ID = Fingerprint(pub)
	}
	return pi
}

func (s *quicSession) OpenStream(ctx context.Context) (Stream, error) {
	st, err := s.conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}
	return quicStream{Stream: st}, nil
}

func (s *quicSession) AcceptStream(ctx context.Context) (Stream, error) {
	st, err := s.conn.AcceptStream(ctx)
	if err != nil {
		return nil, err
	}
	return quicStream{Stream: st}, nil
}

func (s *quicSession) RemoteAddr() net.Addr     { return s.conn.RemoteAddr() }
func (s *quicSession) LocalAddr() net.Addr      { return s.conn.LocalAddr() }
func (s *quicSession) PeerInfo() PeerInfo       { return s.peer }
func (s *quicSession) TransportName() string    { return s.transport }
func (s *quicSession) SupportsDatagrams() bool  { return s.conn.ConnectionState().SupportsDatagrams.Remote }
func (s *quicSession) SendDatagram(p []byte) error { return s.conn.SendDatagram(p) }
func (s *quicSession) ReceiveDatagram(ctx context.Context) ([]byte, error) {
	return s.conn.ReceiveDatagram(ctx)
}

func (s *quicSession) Close() error {
	err := s.conn.CloseWithError(0, "bye")
	if s.tr != nil {
		_ = s.tr.Close()
	}
	if s.pc != nil {
		_ = s.pc.Close()
	}
	return err
}

// QUICTransport implements Transport over QUIC/UDP for usb-quic, tailscale-quic, and lan-quic.
type QUICTransport struct {
	name            string
	netCap          cap.Net
	tailscaleLookup func(netip.Addr) (TailscalePeer, bool)
	tailscale       TailscaleProvider
}

func (q *QUICTransport) Name() string { return q.name }

func (q *QUICTransport) Score(target Target) int {
	host := targetHost(target)
	if host == "" {
		return 0
	}
	ip, err := netip.ParseAddr(host)
	isTS := target.OnTailnet || strings.HasSuffix(strings.ToLower(host), ".ts.net") || (err == nil && isTailscaleAddr(ip.Unmap()))
	isUSB := host == "169.254.15.15" || strings.HasPrefix(host, "169.254.")

	switch q.name {
	case "usb-quic":
		if isUSB {
			return 100
		}
		return 0
	case "tailscale-quic":
		if isTS {
			return 95
		}
		return 0
	case "lan-quic":
		if isUSB || isTS {
			return 10 // lower fallback priority if somehow reachable on LAN
		}
		return 90
	default:
		return 50
	}
}

func (q *QUICTransport) Dial(ctx context.Context, target Target) (Session, error) {
	addr := normalizeTargetAddr(target.Address, target.Port, SharePort)
	ts := target.Tailscale
	if ts == nil {
		ts = q.tailscale
	}
	host, port, _ := net.SplitHostPort(addr)
	ip, parseErr := netip.ParseAddr(strings.TrimSuffix(host, "."))
	isTS := target.OnTailnet || strings.HasSuffix(strings.ToLower(host), ".ts.net") || (parseErr == nil && isTailscaleAddr(ip.Unmap()))
	if ts != nil && ts.Running() && parseErr != nil {
		want := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
		snap := ts.Snapshot(ctx)
		for _, p := range snap.Peers {
			dns := strings.TrimSuffix(strings.ToLower(p.DNSName), ".")
			short, _, _ := strings.Cut(dns, ".")
			if (strings.ToLower(p.HostName) == want || dns == want || (short != "" && short == want)) && p.IP != "" {
				addr = net.JoinHostPort(p.IP, port)
				isTS = true
				break
			}
		}
	}

	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, err
	}
	if uaIP, ok := netip.AddrFromSlice(udpAddr.IP); ok && isTailscaleAddr(uaIP.Unmap()) {
		isTS = true
	}

	var pc net.PacketConn
	switch {
	case isTS && ts != nil && ts.UsesEmbeddedStack() && ts.Running():
		// Use context.Background() so post-handshake dialCtx cancel does not close the active QUIC socket.
		pc, err = ts.ListenPacket(context.Background(), "udp", ":0")
	case q.netCap != nil:
		n, rerr := cap.Ready(ctx, q.netCap)
		if rerr != nil {
			return nil, rerr
		}
		pc, err = cap.ListenPacket(context.Background(), n, "udp4", "0.0.0.0:0")
	default:
		pc, err = net.ListenPacket("udp4", "0.0.0.0:0")
	}
	if err != nil {
		return nil, err
	}
	tlsCfg, err := ClientTLSConfigWith(target.ClientConfig)
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	tr := &quic.Transport{Conn: pc}
	conn, err := tr.Dial(ctx, udpAddr, tlsCfg, &quic.Config{
		MaxIdleTimeout:  30 * time.Second,
		KeepAlivePeriod: 10 * time.Second,
		EnableDatagrams: true,
	})
	if err != nil {
		_ = tr.Close()
		_ = pc.Close()
		return nil, err
	}
	lookup := target.TailscaleLookup
	if lookup == nil {
		lookup = q.tailscaleLookup
	}
	return wrapQUICSession(conn, tr, pc, q.name, lookup), nil
}

// --- HTTPS / TLS 1.3 TCP Fallback Transport & Multiplexed Session ---

// TLSTransport implements Transport ("https") over TLS 1.3 TCP for networks
// where UDP/QUIC is blocked or unavailable.
type TLSTransport struct {
	netCap          cap.Net
	spawn           SpawnFunc
	tailscaleLookup func(netip.Addr) (TailscalePeer, bool)
}

func (t *TLSTransport) Name() string { return "https" }

func (t *TLSTransport) Score(target Target) int {
	if target.HTTPFallbackAddr != "" || targetHost(target) != "" {
		return 60
	}
	return 0
}

func (t *TLSTransport) Dial(ctx context.Context, target Target) (Session, error) {
	rawAddr := target.HTTPFallbackAddr
	if rawAddr == "" {
		rawAddr = normalizeTargetAddr(target.Address, target.Port, SharePort)
	}
	var rawConn net.Conn
	var err error
	if t.netCap != nil {
		var n cap.Net
		n, err = cap.Ready(ctx, t.netCap)
		if err != nil {
			return nil, err
		}
		rawConn, err = n.Dial(ctx, "tcp", rawAddr)
	} else {
		rawConn, err = (&net.Dialer{}).DialContext(ctx, "tcp", rawAddr)
	}
	if err != nil {
		return nil, err
	}
	tlsCfg, err := ClientTLSConfigWith(target.ClientConfig)
	if err != nil {
		_ = rawConn.Close()
		return nil, err
	}
	tc := tls.Client(rawConn, tlsCfg)
	if err := tc.HandshakeContext(ctx); err != nil {
		_ = tc.Close()
		return nil, err
	}
	lookup := target.TailscaleLookup
	if lookup == nil {
		lookup = t.tailscaleLookup
	}
	spawn := t.spawn
	if spawn == nil {
		spawn = defaultSpawn
	}
	return NewTLSSession(tc, true, spawn, "https", lookup), nil
}

const (
	muxOpen byte = 1
	muxData byte = 2
	muxFIN  byte = 3
	muxRST  byte = 4
	muxDgram byte = 5
)

type muxSession struct {
	conn      *tls.Conn
	isClient  bool
	transport string
	peer      PeerInfo
	writeMu   sync.Mutex
	mu        sync.Mutex
	streams   map[uint32]*muxStream
	acceptCh  chan Stream
	dgramCh   chan []byte
	nextID    atomic.Uint32
	closed    chan struct{}
	closeOnce sync.Once
}

// NewTLSSession wraps an already-handshaken TLS 1.3 connection into a multiplexed GoOutside Session.
func NewTLSSession(tc *tls.Conn, isClient bool, spawn SpawnFunc, transportName string, lookup func(netip.Addr) (TailscalePeer, bool)) Session {
	if spawn == nil {
		spawn = defaultSpawn
	}
	if transportName == "" {
		transportName = "https"
	}
	m := &muxSession{
		conn:      tc,
		isClient:  isClient,
		transport: transportName,
		peer:      buildPeerInfo(tc.RemoteAddr(), tc.ConnectionState(), transportName, lookup),
		streams:   make(map[uint32]*muxStream),
		acceptCh:  make(chan Stream, 32),
		dgramCh:   make(chan []byte, 32),
		closed:    make(chan struct{}),
	}
	if isClient {
		m.nextID.Store(1)
	} else {
		m.nextID.Store(2)
	}
	if !spawn(func(_ context.Context) { m.readLoop() }) {
		_ = m.Close()
	}
	return m
}

func (m *muxSession) allocID() uint32 {
	for {
		cur := m.nextID.Load()
		if m.nextID.CompareAndSwap(cur, cur+2) {
			return cur
		}
	}
}

func (m *muxSession) writeFrame(id uint32, kind byte, payload []byte) error {
	if len(payload) > MaxJSONFrame*4 {
		return errors.New("gooutside: mux payload too large")
	}
	var hdr [9]byte
	binary.BigEndian.PutUint32(hdr[0:4], id)
	hdr[4] = kind
	binary.BigEndian.PutUint32(hdr[5:9], uint32(len(payload)))
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	if _, err := m.conn.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := m.conn.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

func (m *muxSession) readLoop() {
	defer m.Close()
	var hdr [9]byte
	for {
		if _, err := io.ReadFull(m.conn, hdr[:]); err != nil {
			return
		}
		id := binary.BigEndian.Uint32(hdr[0:4])
		kind := hdr[4]
		n := binary.BigEndian.Uint32(hdr[5:9])
		if n > MaxJSONFrame*4 {
			return
		}
		var payload []byte
		if n > 0 {
			payload = make([]byte, n)
			if _, err := io.ReadFull(m.conn, payload); err != nil {
				return
			}
		}
		switch kind {
		case muxDgram:
			select {
			case m.dgramCh <- payload:
			default:
			}
		case muxOpen:
			st := m.newStream(id)
			m.mu.Lock()
			m.streams[id] = st
			m.mu.Unlock()
			select {
			case m.acceptCh <- st:
			case <-m.closed:
				return
			}
		case muxData:
			m.mu.Lock()
			st := m.streams[id]
			m.mu.Unlock()
			if st != nil {
				st.push(payload)
			}
		case muxFIN:
			m.mu.Lock()
			st := m.streams[id]
			m.mu.Unlock()
			if st != nil {
				st.closeRemote(io.EOF)
			}
		case muxRST:
			m.mu.Lock()
			st := m.streams[id]
			delete(m.streams, id)
			m.mu.Unlock()
			if st != nil {
				st.closeRemote(errors.New("gooutside: stream reset by peer"))
			}
		}
	}
}

func (m *muxSession) newStream(id uint32) *muxStream {
	return &muxStream{
		id:   id,
		sess: m,
		inCh: make(chan []byte, 64),
	}
}

func (m *muxSession) OpenStream(ctx context.Context) (Stream, error) {
	select {
	case <-m.closed:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}
	id := m.allocID()
	st := m.newStream(id)
	m.mu.Lock()
	m.streams[id] = st
	m.mu.Unlock()
	if err := m.writeFrame(id, muxOpen, nil); err != nil {
		m.mu.Lock()
		delete(m.streams, id)
		m.mu.Unlock()
		return nil, err
	}
	return st, nil
}

func (m *muxSession) AcceptStream(ctx context.Context) (Stream, error) {
	select {
	case st := <-m.acceptCh:
		return st, nil
	case <-m.closed:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *muxSession) RemoteAddr() net.Addr     { return m.conn.RemoteAddr() }
func (m *muxSession) LocalAddr() net.Addr      { return m.conn.LocalAddr() }
func (m *muxSession) PeerInfo() PeerInfo       { return m.peer }
func (m *muxSession) TransportName() string    { return m.transport }
func (m *muxSession) SupportsDatagrams() bool  { return true }
func (m *muxSession) SendDatagram(p []byte) error { return m.writeFrame(0, muxDgram, p) }

func (m *muxSession) ReceiveDatagram(ctx context.Context) ([]byte, error) {
	select {
	case p := <-m.dgramCh:
		return p, nil
	case <-m.closed:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *muxSession) Close() error {
	var err error
	m.closeOnce.Do(func() {
		close(m.closed)
		err = m.conn.Close()
		m.mu.Lock()
		for _, st := range m.streams {
			st.closeRemote(net.ErrClosed)
		}
		m.streams = map[uint32]*muxStream{}
		m.mu.Unlock()
	})
	return err
}

type muxStream struct {
	id   uint32
	sess *muxSession

	inCh     chan []byte
	buf      []byte
	mu       sync.Mutex
	rClosed  bool
	rErr     error
	wClosed  atomic.Bool
}

func (s *muxStream) push(p []byte) {
	s.mu.Lock()
	if s.rClosed {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	select {
	case s.inCh <- p:
	case <-s.sess.closed:
	}
}

func (s *muxStream) closeRemote(err error) {
	s.mu.Lock()
	if !s.rClosed {
		s.rClosed = true
		s.rErr = err
		close(s.inCh)
	}
	s.mu.Unlock()
}

func (s *muxStream) Read(p []byte) (int, error) {
	for len(s.buf) == 0 {
		chunk, ok := <-s.inCh
		if !ok {
			s.mu.Lock()
			err := s.rErr
			s.mu.Unlock()
			if err == nil {
				err = io.EOF
			}
			return 0, err
		}
		s.buf = chunk
	}
	n := copy(p, s.buf)
	s.buf = s.buf[n:]
	return n, nil
}

func (s *muxStream) Write(p []byte) (int, error) {
	if s.wClosed.Load() {
		return 0, net.ErrClosed
	}
	total := 0
	const chunkMax = 64 << 10
	for len(p) > 0 {
		c := p
		if len(c) > chunkMax {
			c = c[:chunkMax]
		}
		if err := s.sess.writeFrame(s.id, muxData, c); err != nil {
			return total, err
		}
		total += len(c)
		p = p[len(c):]
	}
	return total, nil
}

func (s *muxStream) Close() error {
	if s.wClosed.CompareAndSwap(false, true) {
		return s.sess.writeFrame(s.id, muxFIN, nil)
	}
	return nil
}

func (s *muxStream) CancelWrite(code uint64) {
	if s.wClosed.CompareAndSwap(false, true) {
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], code)
		_ = s.sess.writeFrame(s.id, muxRST, b[:])
	}
}

// ServeTLS accepts TLS 1.3 TCP connections on ln (used for the "https" fallback transport).
func ServeTLS(ctx context.Context, ln net.Listener, tlsCfg *tls.Config, spawn SpawnFunc, h Handlers, lookup func(netip.Addr) (TailscalePeer, bool)) error {
	if spawn == nil {
		spawn = defaultSpawn
	}
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		if !spawn(func(cctx context.Context) {
			tc := tls.Server(c, tlsCfg)
			hctx, cancel := context.WithTimeout(cctx, 10*time.Second)
			err := tc.HandshakeContext(hctx)
			cancel()
			if err != nil {
				_ = tc.Close()
				return
			}
			sess := NewTLSSession(tc, false, spawn, "https", lookup)
			ServeSession(cctx, sess, spawn, h)
		}) {
			_ = c.Close()
			return nil
		}
	}
}

func targetHost(t Target) string {
	addr := strings.TrimSpace(t.Address)
	if addr == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return strings.Trim(h, "[]")
	}
	return strings.Trim(addr, "[]")
}

func normalizeTargetAddr(addr string, portHint, defaultPort int) string {
	addr = strings.TrimSpace(addr)
	if _, _, err := net.SplitHostPort(addr); err == nil {
		return addr
	}
	p := portHint
	if p <= 0 {
		p = defaultPort
	}
	return net.JoinHostPort(strings.Trim(addr, "[]"), fmt.Sprintf("%d", p))
}

func isTailscaleAddr(ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	cgnat := netip.MustParsePrefix("100.64.0.0/10")
	ts6 := netip.MustParsePrefix("fd7a:115c:a1e0::/48")
	return cgnat.Contains(ip) || ts6.Contains(ip)
}
