// Package tailscale integrates Tailscale into godeep: a capability-based
// Service managing a tailnet node, VFS-backed state persistence
// (GODEEPDATA:/tailscale/ with ram: fallback), and a cap.Net Router that
// transparently routes tailnet IPs (100.64.0.0/10, fd7a:115c:a1e0::/48)
// and MagicDNS names (*.ts.net) over Tailscale.
package tailscale

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"godeep/kernel/vfs"
)

var (
	// ErrNotRunning is returned when an operation requires an active tailnet.
	ErrNotRunning = errors.New("tailscale is not running (run: tailscale up)")
	// ErrAlreadyRunning is returned when Up is called while already running.
	ErrAlreadyRunning = errors.New("tailscale is already running")
	// ErrUnsupported is returned on builds where tsnet is not available.
	ErrUnsupported = errors.New("tailscale tsnet backend is not yet supported on GOOS=godeep")
)

var (
	// TailscaleIPv4Prefix is the CGNAT range used by Tailscale (100.64.0.0/10).
	TailscaleIPv4Prefix = netip.MustParsePrefix("100.64.0.0/10")
	// TailscaleIPv6Prefix is the ULA range used by Tailscale (fd7a:115c:a1e0::/48).
	TailscaleIPv6Prefix = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

// IsTailnetIP reports whether addr is in Tailscale's IPv4 CGNAT or IPv6 ULA range.
func IsTailnetIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return false
	}
	return TailscaleIPv4Prefix.Contains(addr) || TailscaleIPv6Prefix.Contains(addr)
}

// Config configures a Tailscale node brought up via Service.Up.
type Config struct {
	Hostname   string // default "godeep"
	AuthKey    string // optional tskey-auth-...
	ControlURL string // optional custom control server (e.g. Headscale)
	Ephemeral  bool
	Logf       func(format string, args ...any)
}

// Peer describes a node on the tailnet.
type Peer struct {
	HostName string
	DNSName  string
	IPs      []netip.Addr
	Online   bool
	OS       string
	UserID   int64
	SameUser bool
}

// WhoIsInfo describes a Tailscale peer identified by remote address.
type WhoIsInfo struct {
	NodeName  string
	DNSName   string
	Addresses []netip.Prefix
	UserID    int64
	LoginName string
	SameUser  bool
}

// Status is a snapshot of the local Tailscale node and its peers.
type Status struct {
	BackendState string
	AuthURL      string
	TailnetName  string
	Self         Peer
	MagicDNSSuf  string
	Peers        []Peer
}

// ServiceState is a non-blocking snapshot of Service's lifecycle and last known status.
type ServiceState struct {
	Running   bool
	Starting  bool
	AuthURL   string
	LastError string
	Hostname  string
	Status    Status
	Updated   time.Time
}

// ExtractAuthURL returns an http/https login URL found in a Tailscale log line, or "".
func ExtractAuthURL(msg string) string {
	low := strings.ToLower(msg)
	if !strings.Contains(low, "login.tailscale.com") &&
		!strings.Contains(low, "authenticate") &&
		!strings.Contains(low, "visit:") &&
		!strings.Contains(low, "go to:") &&
		!strings.Contains(low, "authurl") {
		return ""
	}
	for _, tok := range strings.Fields(msg) {
		if strings.HasPrefix(tok, "https://") || strings.HasPrefix(tok, "http://") {
			u := strings.TrimRight(tok, ".,;)]\"'")
			if u != "" {
				return u
			}
		}
	}
	return ""
}

// PingResult is the outcome of a Tailscale ping.
type PingResult struct {
	IP       netip.Addr
	NodeName string
	Latency  time.Duration
	Direct   bool
	DERP     string
}

// backend is the platform-specific Tailscale engine (tsnet).
type backend interface {
	Up(ctx context.Context, cfg Config, fs *vfs.NS, log io.Writer) error
	Down() error
	Status(ctx context.Context) (Status, error)
	Dial(ctx context.Context, network, addr string) (net.Conn, error)
	Listen(ctx context.Context, network, addr string) (net.Listener, error)
	ListenPacket(ctx context.Context, network, addr string) (net.PacketConn, error)
	Ping(ctx context.Context, target string) (PingResult, error)
	WhoIs(ctx context.Context, remoteAddr string) (WhoIsInfo, error)
	IPs() (v4, v6 netip.Addr)
}

// Service owns the lifecycle of godeep's Tailscale node.
// It is safe for concurrent use and passed as a capability (no globals).
type Service struct {
	fs  *vfs.NS
	log io.Writer

	mu        sync.RWMutex
	b         backend
	up        bool
	starting  bool
	authURL   string
	lastErr   string
	hostname  string
	cancelUp  context.CancelFunc
	cached    Status
	cachedAt  time.Time
	upCh      chan struct{} // closed while up; replaced on Down
	magicSuf  string
	peerHosts map[string]netip.Addr
}

// NewService creates a stopped Tailscale Service backed by fs for state persistence.
func NewService(fs *vfs.NS, log io.Writer) *Service {
	if log == nil {
		log = io.Discard
	}
	return &Service{
		fs:        fs,
		log:       log,
		upCh:      make(chan struct{}),
		peerHosts: make(map[string]netip.Addr),
	}
}

// Up starts the Tailscale node with cfg and blocks until it is connected
// or ctx is canceled.
func (s *Service) Up(ctx context.Context, cfg Config) error {
	if cfg.Hostname == "" {
		cfg.Hostname = "godeep"
	}
	s.mu.Lock()
	if s.up || s.starting {
		s.mu.Unlock()
		return ErrAlreadyRunning
	}
	b, err := newBackend()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	uctx, cancel := context.WithCancel(ctx)
	s.b = b
	s.starting = true
	s.cancelUp = cancel
	s.authURL = ""
	s.lastErr = ""
	s.hostname = cfg.Hostname
	s.mu.Unlock()
	defer cancel()

	userLogf := cfg.Logf
	cfg.Logf = func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		if u := ExtractAuthURL(msg); u != "" {
			s.mu.Lock()
			if s.b == b {
				s.authURL = u
			}
			s.mu.Unlock()
		}
		if userLogf != nil {
			userLogf(format, args...)
		} else {
			fmt.Fprintf(s.log, "tailscale: "+format+"\n", args...)
		}
	}

	if err := b.Up(uctx, cfg, s.fs, s.log); err != nil {
		_ = b.Down()
		s.mu.Lock()
		if s.b == b {
			s.b = nil
			s.starting = false
			s.cancelUp = nil
			if ctx.Err() == nil && uctx.Err() != nil {
				// Canceled by Down(): keep lastErr clear.
				s.lastErr = ""
			} else if s.authURL != "" || !errors.Is(err, context.Canceled) {
				s.lastErr = err.Error()
			}
		}
		s.mu.Unlock()
		return err
	}

	st, _ := b.Status(uctx)
	s.mu.Lock()
	if s.b != b {
		s.mu.Unlock()
		_ = b.Down()
		return context.Canceled
	}
	s.up = true
	s.starting = false
	s.cancelUp = nil
	s.authURL = ""
	s.lastErr = ""
	s.cached = cloneStatus(st)
	s.cachedAt = time.Now()
	s.updatePeersLocked(st)
	close(s.upCh)
	s.mu.Unlock()
	return nil
}

// Down stops the Tailscale node and closes all tailnet listeners.
func (s *Service) Down() error {
	s.mu.Lock()
	b := s.b
	cancel := s.cancelUp
	wasUp := s.up
	wasStarting := s.starting
	s.b = nil
	s.up = false
	s.starting = false
	s.cancelUp = nil
	s.authURL = ""
	s.lastErr = ""
	s.magicSuf = ""
	s.cached = Status{}
	s.cachedAt = time.Time{}
	s.peerHosts = make(map[string]netip.Addr)
	if wasUp {
		s.upCh = make(chan struct{})
	}
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if b == nil && !wasUp && !wasStarting {
		return ErrNotRunning
	}
	if b != nil {
		return b.Down()
	}
	return nil
}

// Logout stops the Tailscale node (if running or starting) and deletes saved
// state files from GODEEPDATA and ram.
func (s *Service) Logout() error {
	if err := s.Down(); err != nil && !errors.Is(err, ErrNotRunning) {
		return err
	}
	return newVFSStore(s.fs).ClearState()
}

// Snapshot returns a non-blocking deep copy of the service's current state.
func (s *Service) Snapshot() ServiceState {
	if s == nil {
		return ServiceState{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return ServiceState{
		Running:   s.up,
		Starting:  s.starting,
		AuthURL:   s.authURL,
		LastError: s.lastErr,
		Hostname:  s.hostname,
		Status:    cloneStatus(s.cached),
		Updated:   s.cachedAt,
	}
}

func clonePeer(p Peer) Peer {
	cp := p
	if len(p.IPs) > 0 {
		cp.IPs = append([]netip.Addr(nil), p.IPs...)
	}
	return cp
}

func cloneStatus(st Status) Status {
	cp := st
	cp.Self = clonePeer(st.Self)
	if len(st.Peers) > 0 {
		cp.Peers = make([]Peer, len(st.Peers))
		for i, p := range st.Peers {
			cp.Peers[i] = clonePeer(p)
		}
	}
	return cp
}

// Running reports whether the Tailscale node is currently up.
func (s *Service) Running() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.up
}

// WaitUp blocks until Tailscale is up or ctx is canceled.
func (s *Service) WaitUp(ctx context.Context) error {
	s.mu.RLock()
	ch := s.upCh
	s.mu.RUnlock()
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Status returns the current tailnet status and refreshes cached peer names.
func (s *Service) Status(ctx context.Context) (Status, error) {
	s.mu.RLock()
	b := s.b
	up := s.up
	s.mu.RUnlock()
	if !up || b == nil {
		return Status{}, ErrNotRunning
	}
	st, err := b.Status(ctx)
	if err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	if s.b == b {
		s.cached = cloneStatus(st)
		s.cachedAt = time.Now()
		s.updatePeersLocked(st)
	}
	s.mu.Unlock()
	return st, nil
}

// IPs returns the node's Tailscale IPv4 and IPv6 addresses.
func (s *Service) IPs() (v4, v6 netip.Addr, ok bool) {
	s.mu.RLock()
	b := s.b
	up := s.up
	s.mu.RUnlock()
	if !up || b == nil {
		return netip.Addr{}, netip.Addr{}, false
	}
	v4, v6 = b.IPs()
	return v4, v6, v4.IsValid() || v6.IsValid()
}

// Dial connects to addr over the tailnet.
func (s *Service) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	s.mu.RLock()
	b := s.b
	up := s.up
	s.mu.RUnlock()
	if !up || b == nil {
		return nil, ErrNotRunning
	}
	return b.Dial(ctx, network, addr)
}

// Listen opens a listener on the tailnet (e.g. ":22" for sshd).
func (s *Service) Listen(ctx context.Context, network, addr string) (net.Listener, error) {
	s.mu.RLock()
	b := s.b
	up := s.up
	s.mu.RUnlock()
	if !up || b == nil {
		return nil, ErrNotRunning
	}
	return b.Listen(ctx, network, addr)
}

// ListenPacket opens a packet listener on the tailnet (e.g. "udp", ":5640").
func (s *Service) ListenPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	s.mu.RLock()
	b := s.b
	up := s.up
	s.mu.RUnlock()
	if !up || b == nil {
		return nil, ErrNotRunning
	}
	return b.ListenPacket(ctx, network, addr)
}

// WhoIs identifies a Tailscale peer from its remote ip:port or IP address.
func (s *Service) WhoIs(ctx context.Context, remoteAddr string) (WhoIsInfo, error) {
	s.mu.RLock()
	b := s.b
	up := s.up
	s.mu.RUnlock()
	if !up || b == nil {
		return WhoIsInfo{}, ErrNotRunning
	}
	return b.WhoIs(ctx, remoteAddr)
}

// HasSavedState reports whether persisted Tailscale node state exists in VFS.
func (s *Service) HasSavedState() bool {
	if s == nil {
		return false
	}
	return newVFSStore(s.fs).HasSavedState()
}

// Ping sends a Tailscale ping to target (IP or peer name).
func (s *Service) Ping(ctx context.Context, target string) (PingResult, error) {
	s.mu.RLock()
	b := s.b
	up := s.up
	s.mu.RUnlock()
	if !up || b == nil {
		return PingResult{}, ErrNotRunning
	}
	return b.Ping(ctx, target)
}

// IsTailnetHost reports whether host should be routed through Tailscale:
// a Tailscale IP, a *.ts.net name, a name matching the tailnet's MagicDNS
// suffix, or a known peer short hostname.
func (s *Service) IsTailnetHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return IsTailnetIP(ip)
	}
	if strings.HasSuffix(host, ".ts.net") {
		return true
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.up {
		return false
	}
	if s.magicSuf != "" && strings.HasSuffix(host, "."+s.magicSuf) {
		return true
	}
	_, ok := s.peerHosts[host]
	return ok
}

// LookupPeer resolves a known tailnet peer name (short or FQDN) to its IP.
func (s *Service) LookupPeer(name string) (netip.Addr, bool) {
	key := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	s.mu.RLock()
	defer s.mu.RUnlock()
	ip, ok := s.peerHosts[key]
	return ip, ok
}

func (s *Service) updatePeersLocked(st Status) {
	s.magicSuf = strings.TrimSuffix(strings.ToLower(st.MagicDNSSuf), ".")
	m := make(map[string]netip.Addr, len(st.Peers)*2+2)
	add := func(p Peer) {
		if len(p.IPs) == 0 {
			return
		}
		ip := p.IPs[0]
		if p.HostName != "" {
			m[strings.ToLower(p.HostName)] = ip
		}
		if p.DNSName != "" {
			fqdn := strings.TrimSuffix(strings.ToLower(p.DNSName), ".")
			m[fqdn] = ip
			if short, _, ok := strings.Cut(fqdn, "."); ok && short != "" {
				m[short] = ip
			}
		}
	}
	add(st.Self)
	for _, p := range st.Peers {
		add(p)
	}
	s.peerHosts = m
}

// FormatStatus formats st as a human-readable table for the CLI.
func FormatStatus(st Status) string {
	var b strings.Builder
	fmt.Fprintf(&b, "State: %s\n", st.BackendState)
	if st.TailnetName != "" {
		fmt.Fprintf(&b, "Tailnet: %s\n", st.TailnetName)
	}
	if st.AuthURL != "" {
		fmt.Fprintf(&b, "AuthURL: %s\n", st.AuthURL)
	}
	if len(st.Self.IPs) > 0 {
		fmt.Fprintf(&b, "Self:  %-16s %-24s %s\n", st.Self.IPs[0], st.Self.HostName, st.Self.DNSName)
	}
	if len(st.Peers) > 0 {
		fmt.Fprintf(&b, "\nPeers (%d):\n", len(st.Peers))
		for _, p := range st.Peers {
			ip := "-"
			if len(p.IPs) > 0 {
				ip = p.IPs[0].String()
			}
			state := "offline"
			if p.Online {
				state = "online"
			}
			fmt.Fprintf(&b, "  %-16s %-24s %-8s %s\n", ip, p.HostName, state, p.OS)
		}
	}
	return b.String()
}

// ConfirmTailnet verifies that st reports Running with a valid tailnet IP and
// matches wantTailnet (when non-empty, case-insensitive).
func ConfirmTailnet(st Status, wantTailnet string) (string, error) {
	if st.BackendState != "Running" {
		if st.AuthURL != "" {
			return "", fmt.Errorf("tailscale state is %s (auth URL: %s)", st.BackendState, st.AuthURL)
		}
		return "", fmt.Errorf("tailscale state is %s", st.BackendState)
	}
	if len(st.Self.IPs) == 0 || !st.Self.IPs[0].IsValid() {
		return "", errors.New("tailscale is Running but has no tailnet IP")
	}
	if want := strings.TrimSpace(wantTailnet); want != "" && !strings.EqualFold(strings.TrimSpace(st.TailnetName), want) {
		return "", fmt.Errorf("tailscale joined tailnet %q, want %q", st.TailnetName, want)
	}
	return fmt.Sprintf("tailnet=%s state=%s self=%s (%s) dns=%s peers=%d",
		st.TailnetName, st.BackendState, st.Self.HostName, st.Self.IPs[0], st.Self.DNSName, len(st.Peers)), nil
}
