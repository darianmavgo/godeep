package gooutside

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"godeep/kernel/cap"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
)

const (
	DefaultInbox         = "GODEEPDATA:/goshare"
	DefaultAcceptTimeout = 60 * time.Second
	MaxShareFiles        = 256
	MaxShareBytes        = 4 << 30
	MaxJSONFrame         = 1 << 20
	maxTransferHistory   = 100
)

// ShareFileMeta describes one file in a GoShare transfer offer.
type ShareFileMeta struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	MIME string `json:"mime,omitempty"`
}

// ShareOffer is sent first on StreamShare by the sender.
type ShareOffer struct {
	TransferID string          `json:"transfer_id"`
	SenderID   string          `json:"sender_id"`
	SenderName string          `json:"sender_name"`
	SenderOS   string          `json:"sender_os"`
	Files      []ShareFileMeta `json:"files"`
}

// ShareDecision is returned by the receiver after trust/approval evaluation.
type ShareDecision struct {
	Accepted bool   `json:"accepted"`
	Reason   string `json:"reason,omitempty"`
}

// ShareReceipt is returned by the receiver after all files are written and SHA-256 verified.
type ShareReceipt struct {
	OK    bool     `json:"ok"`
	Saved []string `json:"saved,omitempty"`
	Error string   `json:"error,omitempty"`
}

// TrustedPeer is persisted in settings.GoShareTrusted.
type TrustedPeer struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	PubKey        string    `json:"pub_key"`
	TailscaleNode string    `json:"tailscale_node,omitempty"`
	AddedAt       time.Time `json:"added_at"`
}

// ShareTransfer tracks an active or completed incoming/outgoing GoShare transfer.
type ShareTransfer struct {
	ID         string          `json:"id"`
	Direction  string          `json:"direction"` // "in" or "out"
	PeerID     string          `json:"peer_id"`
	PeerName   string          `json:"peer_name"`
	PeerOS     string          `json:"peer_os,omitempty"`
	PeerPubKey string          `json:"peer_pub_key,omitempty"`
	PeerAddr   string          `json:"peer_addr,omitempty"`
	Transport  string          `json:"transport,omitempty"`
	Files      []ShareFileMeta `json:"files"`
	SavedPaths []string        `json:"saved_paths"`
	TotalBytes int64           `json:"total_bytes"`
	DoneBytes  int64           `json:"done_bytes"`
	State      string          `json:"state"` // "pending", "transferring", "completed", "declined", "failed"
	Error      string          `json:"error,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
	UpdatedAt  time.Time       `json:"updated_at"`
	Trusted    bool            `json:"trusted"`
}

// ShareStatus is a complete snapshot of GoOutside's GoShare service and peers.
type ShareStatus struct {
	ID                 string          `json:"id"`
	PubKey             string          `json:"pub_key"`
	Name               string          `json:"name"`
	OS                 string          `json:"os"`
	ListenAddr         string          `json:"listen_addr"`
	ListenPort         int             `json:"listen_port"`
	HTTPPort           int             `json:"http_port,omitempty"`
	Inbox              string          `json:"inbox"`
	InboxHostPath      string          `json:"inbox_host_path,omitempty"`
	AutoTrustTailscale bool            `json:"auto_trust_tailscale"`
	TailscaleRunning   bool            `json:"tailscale_running"`
	TailscaleIP        string          `json:"tailscale_ip,omitempty"`
	TailscaleDNS       string          `json:"tailscale_dns,omitempty"`
	Transports         []string        `json:"transports"`
	Peers              []PeerRecord    `json:"peers"`
	Trusted            []TrustedPeer   `json:"trusted"`
	Transfers          []ShareTransfer `json:"transfers"`
	PendingCount       int             `json:"pending_count"`
}

// ShareEvent is pushed to subscribers when peers, config, or transfers change.
type ShareEvent struct {
	Kind     string         `json:"kind"` // "offer", "progress", "completed", "declined", "failed", "peers", "config"
	Transfer *ShareTransfer `json:"transfer,omitempty"`
	Peer     *PeerRecord    `json:"peer,omitempty"`
}

// ShareOptions configures ShareService.
type ShareOptions struct {
	Net              cap.Net
	FS               *vfs.NS
	OpenStore        func(context.Context) (*settings.Store, error)
	Spawn            SpawnFunc
	Logf             func(string, ...any)
	OnNotify         func(title, body, page string)
	DeviceName       string
	Inbox            string
	ListenPort       int // 0 = SharePort (5644); <0 = ephemeral :0
	DiscoveryPort    int // 0 = DiscoveryPort (5645); <0 = disabled
	DisableTailscale bool
	Tailscale        TailscaleProvider
	AcceptTimeout    time.Duration
	Router           *Router
	OnDesktop        func(ctx context.Context, peer PeerInfo, st Stream) error
}

// PingPeerResult is returned by ShareService.PingPeer.
type PingPeerResult struct {
	Reachable bool    `json:"reachable"`
	Peer      string  `json:"peer"`
	Addr      string  `json:"addr,omitempty"`
	Transport string  `json:"transport,omitempty"`
	RTTMs     float64 `json:"rtt_ms,omitempty"`
	OS        string  `json:"os,omitempty"`
	Error     string  `json:"error,omitempty"`
}

type pendingOffer struct {
	ch chan shareReply
}

type shareReply struct {
	accept bool
	trust  bool
}

type lanPeerEntry struct {
	rec      PeerRecord
	lastSeen time.Time
}

// ShareService runs GoOutside's peer discovery, Tailscale-aware authentication,
// and GoShare AirDrop-style file sharing service.
type ShareService struct {
	opts   ShareOptions
	spawn  SpawnFunc
	id     Identity
	loaded bool // from the database
	tsProv TailscaleProvider
	ts     *tailscaleTracker
	router *Router

	mu                 sync.RWMutex
	deviceName         string
	inbox              string
	autoTrustTailscale bool
	listenAddr         string
	listenPort         int
	httpPort           int
	trusted            map[string]TrustedPeer
	lanPeers           map[string]lanPeerEntry
	transfers          []*ShareTransfer
	transferByID       map[string]*ShareTransfer
	pending            map[string]*pendingOffer
	subs               map[chan ShareEvent]struct{}
	probeCh            chan struct{}
}

// NewShareService initializes a ShareService (loading persistent identity,
// config, and trusted peers from OpenStore when available).
func NewShareService(ctx context.Context, opts ShareOptions) (*ShareService, error) {
	if opts.Spawn == nil {
		opts.Spawn = defaultSpawn
	}
	if opts.AcceptTimeout <= 0 {
		opts.AcceptTimeout = DefaultAcceptTimeout
	}

	ts := newTailscaleTracker(opts.DisableTailscale, opts.Tailscale)
	router := opts.Router
	if router == nil {
		router = NewDefaultRouterWith(opts.Net, opts.Spawn, ts.LookupIP, opts.Tailscale)
	}

	s := &ShareService{
		opts:               opts,
		spawn:              opts.Spawn,
		tsProv:             opts.Tailscale,
		ts:                 ts,
		router:             router,
		deviceName:         strings.TrimSpace(opts.DeviceName),
		inbox:              strings.TrimSpace(opts.Inbox),
		autoTrustTailscale: true,
		trusted:            map[string]TrustedPeer{},
		lanPeers:           make(map[string]lanPeerEntry),
		transferByID:       make(map[string]*ShareTransfer),
		pending:            make(map[string]*pendingOffer),
		subs:               make(map[chan ShareEvent]struct{}),
		probeCh:            make(chan struct{}, 1),
	}
	if err := s.load(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// load reads the identity, the config and the trusted peers from the database.
// Without one (a disk may come up late) the identity is a temporary one, and
// Run asks again.
func (s *ShareService) load(ctx context.Context) error {
	var st *settings.Store
	if s.opts.OpenStore != nil {
		st, _ = s.opts.OpenStore(ctx)
	}
	id, err := LoadOrCreateIdentity(ctx, st)
	if err != nil {
		return err
	}
	devName, inbox := strings.TrimSpace(s.opts.DeviceName), strings.TrimSpace(s.opts.Inbox)
	autoTrustTS := true
	trusted := map[string]TrustedPeer{}
	if st != nil {
		if v, ok, _ := getConfigStr(ctx, st, "device_name"); ok && v != "" && devName == "" {
			devName = v
		}
		if v, ok, _ := getConfigStr(ctx, st, "inbox"); ok && v != "" && inbox == "" {
			inbox = v
		}
		var tsBool bool
		if ok, err := st.Get(ctx, settings.GoShareConfig, "auto_trust_tailscale", &tsBool); err == nil && ok {
			autoTrustTS = tsBool
		}
		if items, err := settings.Of[TrustedPeer](st, settings.GoShareTrusted).Map(ctx); err == nil {
			for k, tp := range items {
				if tp.ID == "" {
					tp.ID = k
				}
				trusted[tp.ID] = tp
			}
		}
	}
	if devName == "" {
		if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
			devName = strings.TrimSpace(hn)
		} else {
			devName = "godeep-" + runtime.GOOS
		}
	}
	if inbox == "" {
		inbox = DefaultInbox
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.id, s.loaded = id, st != nil || s.opts.OpenStore == nil
	s.deviceName, s.inbox, s.autoTrustTailscale = devName, inbox, autoTrustTS
	for k, tp := range trusted {
		s.trusted[k] = tp
	}
	return nil
}

func (s *ShareService) identity() Identity {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.id
}

func getConfigStr(ctx context.Context, st *settings.Store, key string) (string, bool, error) {
	var v string
	ok, err := st.Get(ctx, settings.GoShareConfig, key, &v)
	return v, ok, err
}

// Run binds GoOutside's Share QUIC listener (and TLS/TCP fallback + LAN discovery)
// and serves until ctx is canceled.
func (s *ShareService) Run(ctx context.Context) error {
	s.mu.RLock()
	loaded := s.loaded
	s.mu.RUnlock()
	if !loaded {
		if err := s.load(ctx); err != nil {
			return err
		}
	}
	tlsCfg, err := ShareServerTLSConfig(s.identity())
	if err != nil {
		return err
	}

	prefPort := SharePort
	if s.opts.ListenPort > 0 {
		prefPort = s.opts.ListenPort
	} else if s.opts.ListenPort < 0 {
		prefPort = 0
	}

	pc, err := listenShareUDP(ctx, s.opts.Net, prefPort)
	if err != nil {
		return err
	}
	defer pc.Close()

	udpPort := 0
	if ua, ok := pc.LocalAddr().(*net.UDPAddr); ok {
		udpPort = ua.Port
	} else if _, ps, err := net.SplitHostPort(pc.LocalAddr().String()); err == nil {
		udpPort, _ = strconv.Atoi(ps)
	}

	// Also open a TLS 1.3 TCP fallback listener ("https" transport) on the same port when possible.
	var tcpLn net.Listener
	if s.opts.Net != nil && runtime.GOOS == "godeep" {
		if n, err := cap.Ready(ctx, s.opts.Net); err == nil {
			tcpLn, _ = n.Listen(ctx, "tcp4", fmt.Sprintf(":%d", udpPort))
			if tcpLn == nil {
				tcpLn, _ = n.Listen(ctx, "tcp4", ":0")
			}
		}
	} else if runtime.GOOS != "godeep" {
		tcpLn, _ = (&net.ListenConfig{}).Listen(ctx, "tcp4", fmt.Sprintf("0.0.0.0:%d", udpPort))
		if tcpLn == nil {
			tcpLn, _ = (&net.ListenConfig{}).Listen(ctx, "tcp4", "0.0.0.0:0")
		}
	}
	httpPort := 0
	if tcpLn != nil {
		if ta, ok := tcpLn.Addr().(*net.TCPAddr); ok {
			httpPort = ta.Port
		}
	}

	s.mu.Lock()
	s.listenAddr = pc.LocalAddr().String()
	s.listenPort = udpPort
	s.httpPort = httpPort
	s.mu.Unlock()

	if s.opts.Logf != nil {
		// Deliberately distinct from admin "gooutside: listening on udp ..."
		// so tests/gooutside/pair_test.go assertions on admin binds stay exact.
		s.opts.Logf("gooutside/share: listening on %s (id=%s, name=%s, http=%d)", pc.LocalAddr(), s.identity().ID, s.deviceName, httpPort)
	}

	handlers := Handlers{
		Hello:   s.handleHello,
		Share:   s.handleShareStream,
		Desktop: s.opts.OnDesktop,
	}

	if tcpLn != nil {
		s.spawn(func(tctx context.Context) {
			_ = ServeTLS(tctx, tcpLn, tlsCfg, s.spawn, handlers, s.ts.LookupIP)
		})
	}

	s.spawn(func(dctx context.Context) {
		runDiscovery(
			dctx,
			s.opts.Net,
			s.spawn,
			s.opts.DiscoveryPort,
			s.selfBeacon,
			s.onBeacon,
			s.probeCh,
			s.opts.Logf,
		)
	})

	// Warm initial Tailscale snapshot in background.
	s.spawn(func(tctx context.Context) {
		_ = s.ts.Snapshot(tctx, true)
	})

	if s.tsProv != nil && s.tsProv.UsesEmbeddedStack() && !s.opts.DisableTailscale {
		s.spawn(func(tsCtx context.Context) {
			s.serveTailscaleLoop(tsCtx, prefPort, handlers)
		})
	}

	return ServeWithConfig(ctx, pc, ServerConfig{
		TLSConfig:          tlsCfg,
		MaxIncomingStreams: 32,
		Spawn:              s.spawn,
		TransportName:      "lan-quic",
		TailscaleLookup:    s.ts.LookupIP,
	}, handlers)
}

func (s *ShareService) serveTailscaleLoop(ctx context.Context, prefPort int, handlers Handlers) {
	tsPort := SharePort
	if prefPort > 0 {
		tsPort = prefPort
	}
	for ctx.Err() == nil {
		if err := s.tsProv.WaitUp(ctx); err != nil {
			return
		}
		_ = s.ts.Snapshot(ctx, true)
		tlsCfg, err := ShareServerTLSConfig(s.identity())
		if err != nil {
			return
		}
		tpc, err := s.tsProv.ListenPacket(ctx, "udp", fmt.Sprintf(":%d", tsPort))
		if err != nil && tsPort != 0 {
			tpc, err = s.tsProv.ListenPacket(ctx, "udp", ":0")
		}
		if err != nil {
			if s.opts.Logf != nil {
				s.opts.Logf("gooutside/share/tailscale: listen udp :%d: %v", tsPort, err)
			}
			select {
			case <-time.After(2 * time.Second):
			case <-ctx.Done():
				return
			}
			continue
		}
		if tln, lerr := s.tsProv.Listen(ctx, "tcp", fmt.Sprintf(":%d", tsPort)); lerr == nil {
			s.spawn(func(tctx context.Context) {
				_ = ServeTLS(tctx, tln, tlsCfg, s.spawn, handlers, s.ts.LookupIP)
			})
		}
		if s.opts.Logf != nil {
			s.opts.Logf("gooutside/share/tailscale: listening on udp %s (tailscale-quic)", tpc.LocalAddr())
		}
		_ = ServeWithConfig(ctx, tpc, ServerConfig{
			TLSConfig:          tlsCfg,
			MaxIncomingStreams: 32,
			Spawn:              s.spawn,
			TransportName:      "tailscale-quic",
			TailscaleLookup:    s.ts.LookupIP,
		}, handlers)
		_ = tpc.Close()
		if s.tsProv.Running() {
			select {
			case <-time.After(2 * time.Second):
			case <-ctx.Done():
				return
			}
		}
	}
}

// PingPeer measures GoOutside/GoShare QUIC Hello latency to target (LAN or Tailscale).
func (s *ShareService) PingPeer(ctx context.Context, target string) PingPeerResult {
	target = strings.TrimSpace(target)
	if target == "" {
		return PingPeerResult{Peer: target, Error: "peer required"}
	}
	dialTarget, peerRec := s.resolveSendTarget(ctx, target)
	dialTarget.ClientConfig.ClientKey = s.identity().Priv
	dialTarget.TailscaleLookup = s.ts.LookupIP
	dialTarget.Tailscale = s.tsProv

	peerLabel := peerRec.Name
	if peerLabel == "" {
		peerLabel = target
	}

	pctx, pcancel := context.WithTimeout(ctx, 8*time.Second)
	defer pcancel()

	start := time.Now()
	cl, chosenTransport, err := s.router.DialAuto(pctx, dialTarget)
	if err != nil {
		res := PingPeerResult{
			Reachable: false,
			Peer:      peerLabel,
			Addr:      dialTarget.Address,
			Error:     err.Error(),
		}
		if s.tsProv != nil && s.tsProv.Running() && dialTarget.OnTailnet {
			if lat, direct, derp, perr := s.tsProv.Ping(pctx, target); perr == nil {
				mode := "direct"
				if !direct && derp != "" {
					mode = "derp:" + derp
				}
				res.Error = fmt.Sprintf("%s (tailscale ICMP ping ok: %.1f ms %s)", err, float64(lat.Microseconds())/1000.0, mode)
			}
		}
		return res
	}
	defer cl.Close()

	hi, herr := cl.Hello(pctx)
	rtt := float64(time.Since(start).Microseconds()) / 1000.0
	if herr != nil {
		return PingPeerResult{
			Reachable: false,
			Peer:      peerLabel,
			Addr:      dialTarget.Address,
			Transport: chosenTransport,
			RTTMs:     rtt,
			Error:     herr.Error(),
		}
	}
	remoteOS := hi.OS
	if remoteOS == "" {
		remoteOS = peerRec.OS
	}
	return PingPeerResult{
		Reachable: true,
		Peer:      peerLabel,
		Addr:      dialTarget.Address,
		Transport: chosenTransport,
		RTTMs:     rtt,
		OS:        remoteOS,
	}
}

func (s *ShareService) selfBeacon() Beacon {
	tsSnap := s.ts.Snapshot(context.Background(), false)
	s.mu.RLock()
	defer s.mu.RUnlock()
	return Beacon{
		Magic:       BeaconMagic,
		ID:          s.identity().ID,
		PubKey:      hex.EncodeToString(s.identity().Pub),
		Name:        s.deviceName,
		OS:          runtime.GOOS,
		Port:        s.listenPort,
		TailscaleIP: tsSnap.Self.IP,
	}
}

func (s *ShareService) onBeacon(b Beacon, from *net.UDPAddr) {
	ip := from.IP.String()
	now := time.Now()
	transport := "lan-quic"
	var tsDNS string
	var onTS, sameUser bool
	if addr, err := netip.ParseAddr(ip); err == nil {
		if tp, ok := s.ts.LookupIP(addr); ok {
			transport = "tailscale-quic"
			tsDNS = tp.DNSName
			onTS = true
			sameUser = tp.SameUser
		} else if isTailscaleAddr(addr.Unmap()) {
			transport = "tailscale-quic"
			onTS = true
		}
	}
	if !onTS && b.TailscaleIP != "" {
		if addr, err := netip.ParseAddr(b.TailscaleIP); err == nil {
			if tp, ok := s.ts.LookupIP(addr); ok {
				tsDNS = tp.DNSName
				onTS = true
				sameUser = tp.SameUser
			}
		}
	}

	s.mu.Lock()
	_, isTrusted := s.trusted[b.ID]
	_, existed := s.lanPeers[b.ID]
	rec := PeerRecord{
		ID:           b.ID,
		PubKey:       b.PubKey,
		Name:         b.Name,
		OS:           b.OS,
		Addr:         ip,
		Port:         b.Port,
		Transport:    transport,
		TailscaleDNS: tsDNS,
		OnTailnet:    onTS,
		SameUser:     sameUser,
		Online:       true,
		Trusted:      isTrusted,
		LastSeen:     now,
	}
	s.lanPeers[b.ID] = lanPeerEntry{rec: rec, lastSeen: now}
	s.mu.Unlock()

	if !existed {
		s.emit(ShareEvent{Kind: "peers", Peer: &rec})
	}
}

func (s *ShareService) handleHello(_ context.Context, peer PeerInfo) HelloInfo {
	s.mu.RLock()
	name := s.deviceName
	s.mu.RUnlock()
	caps := []string{"share", "hello"}
	if s.opts.OnDesktop != nil {
		caps = append(caps, "desktop")
	}
	return HelloInfo{
		ID:           s.identity().ID,
		PubKey:       hex.EncodeToString(s.identity().Pub),
		Name:         name,
		OS:           runtime.GOOS,
		Transport:    peer.Transport,
		Capabilities: caps,
		Transports:   s.router.Transports(),
	}
}

// RefreshPeers triggers an immediate LAN discovery probe and Tailscale status refresh.
func (s *ShareService) RefreshPeers(ctx context.Context) {
	select {
	case s.probeCh <- struct{}{}:
	default:
	}
	_ = s.ts.Snapshot(ctx, true)
	s.emit(ShareEvent{Kind: "peers"})
}

// Subscribe returns a channel receiving live GoShare events until ctx ends.
func (s *ShareService) Subscribe(ctx context.Context) <-chan ShareEvent {
	ch := make(chan ShareEvent, 32)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	context.AfterFunc(ctx, func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	})
	return ch
}

func (s *ShareService) emit(ev ShareEvent) {
	s.mu.RLock()
	for ch := range s.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	s.mu.RUnlock()
}

// Status returns a complete snapshot of GoShare identity, config, peers, and transfers.
func (s *ShareService) Status(ctx context.Context) ShareStatus {
	tsSnap := s.ts.Snapshot(ctx, false)

	s.mu.Lock()
	now := time.Now()
	for id, ent := range s.lanPeers {
		if now.Sub(ent.lastSeen) > peerTTL {
			delete(s.lanPeers, id)
		}
	}

	trustedList := make([]TrustedPeer, 0, len(s.trusted))
	trustedByTS := make(map[string]TrustedPeer)
	for _, tp := range s.trusted {
		trustedList = append(trustedList, tp)
		if tp.TailscaleNode != "" {
			trustedByTS[tp.TailscaleNode] = tp
		}
	}
	sort.Slice(trustedList, func(i, j int) bool {
		return strings.ToLower(trustedList[i].Name) < strings.ToLower(trustedList[j].Name)
	})

	peersByID := make(map[string]PeerRecord, len(s.lanPeers)+len(tsSnap.Peers))
	byIP := make(map[string]string)
	for id, ent := range s.lanPeers {
		p := ent.rec
		_, p.Trusted = s.trusted[id]
		peersByID[id] = p
		if p.Addr != "" {
			byIP[p.Addr] = id
		}
	}

	if tsSnap.Running {
		for _, tp := range tsSnap.Peers {
			if !tp.Online || tp.IP == "" {
				continue
			}
			if existingID, ok := byIP[tp.IP]; ok {
				p := peersByID[existingID]
				p.OnTailnet = true
				p.SameUser = tp.SameUser
				p.TailscaleDNS = tp.DNSName
				peersByID[existingID] = p
				continue
			}
			id := "ts:" + tp.NodeID
			pubKey := ""
			isTrusted := false
			if tr, ok := trustedByTS[tp.NodeID]; ok {
				id = tr.ID
				pubKey = tr.PubKey
				isTrusted = true
			}
			// If a LAN peer already gave us its Tailscale IP, don't duplicate.
			dup := false
			for _, existing := range peersByID {
				if existing.TailscaleDNS != "" && existing.TailscaleDNS == tp.DNSName {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			name := tp.HostName
			if name == "" {
				name = strings.TrimSuffix(tp.DNSName, ".")
			}
			peersByID[id] = PeerRecord{
				ID:           id,
				PubKey:       pubKey,
				Name:         name,
				OS:           tp.OS,
				Addr:         tp.IP,
				Port:         SharePort,
				Transport:    "tailscale-quic",
				TailscaleDNS: tp.DNSName,
				OnTailnet:    true,
				SameUser:     tp.SameUser,
				Online:       true,
				Trusted:      isTrusted,
				LastSeen:     now,
			}
		}
	}

	peers := make([]PeerRecord, 0, len(peersByID))
	for _, p := range peersByID {
		peers = append(peers, p)
	}
	sort.Slice(peers, func(i, j int) bool {
		if peers[i].Trusted != peers[j].Trusted {
			return peers[i].Trusted
		}
		return strings.ToLower(peers[i].Name) < strings.ToLower(peers[j].Name)
	})

	transfers := make([]ShareTransfer, 0, len(s.transfers))
	pendingCount := 0
	for i := len(s.transfers) - 1; i >= 0; i-- {
		cp := cloneTransfer(s.transfers[i])
		if cp.State == "pending" {
			pendingCount++
		}
		transfers = append(transfers, cp)
	}

	inbox := s.inbox
	name := s.deviceName
	autoTrustTS := s.autoTrustTailscale
	laddr := s.listenAddr
	lport := s.listenPort
	hport := s.httpPort
	s.mu.Unlock()

	return ShareStatus{
		ID:                 s.identity().ID,
		PubKey:             hex.EncodeToString(s.identity().Pub),
		Name:               name,
		OS:                 runtime.GOOS,
		ListenAddr:         laddr,
		ListenPort:         lport,
		HTTPPort:           hport,
		Inbox:              inbox,
		InboxHostPath:      ResolveInboxHostPath(inbox),
		AutoTrustTailscale: autoTrustTS,
		TailscaleRunning:   tsSnap.Running,
		TailscaleIP:        tsSnap.Self.IP,
		TailscaleDNS:       tsSnap.Self.DNSName,
		Transports:         s.router.Transports(),
		Peers:              peers,
		Trusted:            trustedList,
		Transfers:          transfers,
		PendingCount:       pendingCount,
	}
}

// SetConfig updates GoShare's device name, inbox path, and/or auto-trust Tailscale setting.
func (s *ShareService) SetConfig(ctx context.Context, deviceName, inbox string, autoTrustTailscale *bool) error {
	deviceName = strings.TrimSpace(deviceName)
	inbox = strings.TrimSpace(inbox)

	s.mu.Lock()
	if deviceName != "" {
		s.deviceName = deviceName
	}
	if inbox != "" {
		s.inbox = inbox
	}
	if autoTrustTailscale != nil {
		s.autoTrustTailscale = *autoTrustTailscale
	}
	curName := s.deviceName
	curInbox := s.inbox
	curTS := s.autoTrustTailscale
	s.mu.Unlock()

	if s.opts.OpenStore != nil {
		if st, err := s.opts.OpenStore(ctx); err == nil && st != nil {
			if err := st.Put(ctx, settings.GoShareConfig, "device_name", curName); err != nil {
				return err
			}
			if err := st.Put(ctx, settings.GoShareConfig, "inbox", curInbox); err != nil {
				return err
			}
			if err := st.Put(ctx, settings.GoShareConfig, "auto_trust_tailscale", curTS); err != nil {
				return err
			}
		}
	}
	s.emit(ShareEvent{Kind: "config"})
	select {
	case s.probeCh <- struct{}{}:
	default:
	}
	return nil
}

// Trust adds or updates a trusted peer in memory and settings.GoShareTrusted.
func (s *ShareService) Trust(ctx context.Context, tp TrustedPeer) error {
	if tp.ID == "" && tp.PubKey != "" {
		if b, err := hex.DecodeString(tp.PubKey); err == nil {
			tp.ID = Fingerprint(ed25519.PublicKey(b))
		}
	}
	if tp.ID == "" {
		return errors.New("gooutside: empty trusted peer ID")
	}
	if tp.AddedAt.IsZero() {
		tp.AddedAt = time.Now().UTC()
	}

	s.mu.Lock()
	s.trusted[tp.ID] = tp
	if ent, ok := s.lanPeers[tp.ID]; ok {
		ent.rec.Trusted = true
		s.lanPeers[tp.ID] = ent
	}
	s.mu.Unlock()

	if s.opts.OpenStore != nil {
		if st, err := s.opts.OpenStore(ctx); err == nil && st != nil {
			if err := settings.Of[TrustedPeer](st, settings.GoShareTrusted).Put(ctx, tp.ID, tp); err != nil {
				return err
			}
		}
	}
	s.emit(ShareEvent{Kind: "peers"})
	return nil
}

// Untrust removes a peer from trusted storage.
func (s *ShareService) Untrust(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("gooutside: peer id required")
	}
	s.mu.Lock()
	delete(s.trusted, id)
	if ent, ok := s.lanPeers[id]; ok {
		ent.rec.Trusted = false
		s.lanPeers[id] = ent
	}
	s.mu.Unlock()

	if s.opts.OpenStore != nil {
		if st, err := s.opts.OpenStore(ctx); err == nil && st != nil {
			if err := st.Delete(ctx, settings.GoShareTrusted, id); err != nil {
				return err
			}
		}
	}
	s.emit(ShareEvent{Kind: "peers"})
	return nil
}

// Respond accepts or declines a pending incoming GoShare offer.
func (s *ShareService) Respond(ctx context.Context, transferID string, accept, trust bool) error {
	s.mu.Lock()
	po := s.pending[transferID]
	t := s.transferByID[transferID]
	if po == nil || t == nil {
		s.mu.Unlock()
		return fmt.Errorf("gooutside: no pending transfer %q", transferID)
	}
	delete(s.pending, transferID)
	var tp TrustedPeer
	if accept && trust && t.PeerID != "" {
		tp = TrustedPeer{
			ID:      t.PeerID,
			Name:    t.PeerName,
			PubKey:  t.PeerPubKey,
			AddedAt: time.Now().UTC(),
		}
		if ua, err := net.ResolveUDPAddr("udp", t.PeerAddr); err == nil {
			if ip, ok := netip.AddrFromSlice(ua.IP); ok {
				if tsp, ok := s.ts.LookupIP(ip.Unmap()); ok {
					tp.TailscaleNode = tsp.NodeID
				}
			}
		}
	}
	s.mu.Unlock()

	if accept && trust && tp.ID != "" {
		_ = s.Trust(ctx, tp)
	}

	select {
	case po.ch <- shareReply{accept: accept, trust: trust}:
	default:
	}
	return nil
}

// SendFiles dials target via Router.DialAuto and transfers all files at paths.
func (s *ShareService) SendFiles(ctx context.Context, target string, paths []string) (ShareTransfer, error) {
	if len(paths) == 0 {
		return ShareTransfer{}, errors.New("gooutside: no files to send")
	}
	if len(paths) > MaxShareFiles {
		return ShareTransfer{}, fmt.Errorf("gooutside: too many files (%d > %d)", len(paths), MaxShareFiles)
	}

	sources := make([]sendSource, 0, len(paths))
	metas := make([]ShareFileMeta, 0, len(paths))
	var totalBytes int64
	for _, p := range paths {
		src, err := openSendSource(ctx, s.opts.FS, p)
		if err != nil {
			return ShareTransfer{}, err
		}
		totalBytes += src.meta.Size
		if totalBytes > MaxShareBytes {
			return ShareTransfer{}, fmt.Errorf("gooutside: transfer exceeds %d bytes", MaxShareBytes)
		}
		sources = append(sources, src)
		metas = append(metas, src.meta)
	}

	dialTarget, peerRec := s.resolveSendTarget(ctx, target)
	dialTarget.ClientConfig.ClientKey = s.identity().Priv
	dialTarget.TailscaleLookup = s.ts.LookupIP
	dialTarget.Tailscale = s.tsProv

	dctx, dcancel := context.WithTimeout(ctx, 15*time.Second)
	cl, chosenTransport, err := s.router.DialAuto(dctx, dialTarget)
	dcancel()
	if err != nil {
		return ShareTransfer{}, err
	}
	defer cl.Close()

	st, err := cl.OpenShareStream(ctx)
	if err != nil {
		return ShareTransfer{}, err
	}
	defer st.Close()

	tid := newTransferID()
	s.mu.RLock()
	selfName := s.deviceName
	s.mu.RUnlock()

	peerID := peerRec.ID
	if peerID == "" {
		if pi := cl.Session().PeerInfo(); pi.ID != "" {
			peerID = pi.ID
		} else {
			peerID = target
		}
	}
	peerName := peerRec.Name
	if peerName == "" {
		peerName = target
	}

	tr := &ShareTransfer{
		ID:         tid,
		Direction:  "out",
		PeerID:     peerID,
		PeerName:   peerName,
		PeerOS:     peerRec.OS,
		PeerPubKey: peerRec.PubKey,
		PeerAddr:   dialTarget.Address,
		Transport:  chosenTransport,
		Files:      metas,
		SavedPaths: []string{},
		TotalBytes: totalBytes,
		State:      "transferring",
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
		Trusted:    peerRec.Trusted,
	}
	s.recordTransfer(tr)
	s.emitProgress("progress", tr)

	offer := ShareOffer{
		TransferID: tid,
		SenderID:   s.identity().ID,
		SenderName: selfName,
		SenderOS:   runtime.GOOS,
		Files:      metas,
	}
	if err := writeJSONFrame(st, offer); err != nil {
		s.failTransfer(tr, err)
		return cloneTransfer(tr), err
	}

	var dec ShareDecision
	if err := readJSONFrame(st, &dec); err != nil {
		s.failTransfer(tr, err)
		return cloneTransfer(tr), err
	}
	if !dec.Accepted {
		reason := dec.Reason
		if reason == "" {
			reason = "declined by peer"
		}
		s.mu.Lock()
		tr.State = "declined"
		tr.Error = reason
		tr.UpdatedAt = time.Now().UTC()
		s.mu.Unlock()
		s.emitProgress("declined", tr)
		return cloneTransfer(tr), fmt.Errorf("gooutside: %s", reason)
	}

	var lastEmit time.Time
	for _, src := range sources {
		rc, err := src.open()
		if err != nil {
			s.failTransfer(tr, err)
			return cloneTransfer(tr), err
		}
		h := sha256.New()
		mw := io.MultiWriter(st, h)
		buf := make([]byte, 64<<10)
		var sent int64
		for sent < src.meta.Size {
			if err := ctx.Err(); err != nil {
				_ = rc.Close()
				s.failTransfer(tr, err)
				return cloneTransfer(tr), err
			}
			want := len(buf)
			if rem := src.meta.Size - sent; rem < int64(want) {
				want = int(rem)
			}
			n, rerr := rc.Read(buf[:want])
			if n > 0 {
				if _, werr := mw.Write(buf[:n]); werr != nil {
					_ = rc.Close()
					s.failTransfer(tr, werr)
					return cloneTransfer(tr), werr
				}
				sent += int64(n)
				s.mu.Lock()
				tr.DoneBytes += int64(n)
				tr.UpdatedAt = time.Now().UTC()
				s.mu.Unlock()
				if time.Since(lastEmit) >= 100*time.Millisecond {
					lastEmit = time.Now()
					s.emitProgress("progress", tr)
				}
			}
			if rerr != nil {
				if rerr == io.EOF && sent == src.meta.Size {
					break
				}
				_ = rc.Close()
				if rerr == io.EOF {
					rerr = io.ErrUnexpectedEOF
				}
				s.failTransfer(tr, rerr)
				return cloneTransfer(tr), rerr
			}
		}
		_ = rc.Close()
		sum := h.Sum(nil)
		if _, err := st.Write(sum); err != nil {
			s.failTransfer(tr, err)
			return cloneTransfer(tr), err
		}
	}

	var receipt ShareReceipt
	if err := readJSONFrame(st, &receipt); err != nil {
		s.failTransfer(tr, err)
		return cloneTransfer(tr), err
	}
	if !receipt.OK {
		err := errors.New(receipt.Error)
		s.failTransfer(tr, err)
		return cloneTransfer(tr), err
	}

	s.mu.Lock()
	tr.State = "completed"
	tr.DoneBytes = tr.TotalBytes
	tr.SavedPaths = append([]string{}, receipt.Saved...)
	tr.UpdatedAt = time.Now().UTC()
	s.mu.Unlock()
	s.emitProgress("completed", tr)
	return cloneTransfer(tr), nil
}

func (s *ShareService) resolveSendTarget(ctx context.Context, target string) (Target, PeerRecord) {
	st := s.Status(ctx)
	for _, p := range st.Peers {
		if peerDisplayMatch(p, target) {
			var srvKey ed25519.PublicKey
			if p.PubKey != "" {
				if b, err := hex.DecodeString(p.PubKey); err == nil && len(b) == ed25519.PublicKeySize {
					srvKey = ed25519.PublicKey(b)
				}
			}
			port := p.Port
			if port <= 0 {
				port = SharePort
			}
			return Target{
				Address:   net.JoinHostPort(p.Addr, strconv.Itoa(port)),
				Port:      port,
				OnTailnet: p.OnTailnet,
				ClientConfig: ClientConfig{
					ServerKey: srvKey,
				},
			}, p
		}
	}

	if tp, ok := s.ts.ResolvePeer(target); ok && tp.IP != "" {
		return Target{
			Address:   net.JoinHostPort(tp.IP, strconv.Itoa(SharePort)),
			Port:      SharePort,
			OnTailnet: true,
		}, PeerRecord{
			ID:           "ts:" + tp.NodeID,
			Name:         tp.HostName,
			OS:           tp.OS,
			Addr:         tp.IP,
			Port:         SharePort,
			Transport:    "tailscale-quic",
			TailscaleDNS: tp.DNSName,
			OnTailnet:    true,
			SameUser:     tp.SameUser,
		}
	}

	return Target{
		Address: normalizeTargetAddr(target, SharePort, SharePort),
		Port:    SharePort,
	}, PeerRecord{Name: target, Addr: target}
}

func (s *ShareService) handleShareStream(ctx context.Context, peer PeerInfo, st Stream) error {
	if len(peer.PubKey) == 0 {
		_ = writeJSONFrame(st, ShareDecision{Accepted: false, Reason: "missing client certificate"})
		return errors.New("gooutside: missing peer public key")
	}

	var offer ShareOffer
	if err := readJSONFrame(st, &offer); err != nil {
		return err
	}
	if offer.SenderID != peer.ID {
		_ = writeJSONFrame(st, ShareDecision{Accepted: false, Reason: "sender identity mismatch"})
		return errors.New("gooutside: sender ID mismatch")
	}
	if len(offer.Files) == 0 || len(offer.Files) > MaxShareFiles {
		_ = writeJSONFrame(st, ShareDecision{Accepted: false, Reason: "invalid file count"})
		return errors.New("gooutside: invalid file count")
	}

	var totalBytes int64
	cleanFiles := make([]ShareFileMeta, 0, len(offer.Files))
	for _, f := range offer.Files {
		if f.Size < 0 {
			_ = writeJSONFrame(st, ShareDecision{Accepted: false, Reason: "negative file size"})
			return errors.New("gooutside: negative file size")
		}
		name, err := SanitizeFilename(f.Name)
		if err != nil {
			_ = writeJSONFrame(st, ShareDecision{Accepted: false, Reason: err.Error()})
			return err
		}
		totalBytes += f.Size
		if totalBytes > MaxShareBytes {
			_ = writeJSONFrame(st, ShareDecision{Accepted: false, Reason: "transfer too large"})
			return errors.New("gooutside: transfer exceeds limit")
		}
		f.Name = name
		cleanFiles = append(cleanFiles, f)
	}

	tid := offer.TransferID
	if tid == "" {
		tid = newTransferID()
	}
	senderName := strings.TrimSpace(offer.SenderName)
	if senderName == "" && peer.Tailscale != nil && peer.Tailscale.HostName != "" {
		senderName = peer.Tailscale.HostName
	}
	if senderName == "" {
		senderName = peer.ID
	}

	s.mu.Lock()
	_, trusted := s.trusted[peer.ID]
	autoTS := s.autoTrustTailscale && peer.Tailscale != nil && peer.Tailscale.SameUser
	inbox := s.inbox
	s.mu.Unlock()

	autoAccept := trusted || autoTS
	tr := &ShareTransfer{
		ID:         tid,
		Direction:  "in",
		PeerID:     peer.ID,
		PeerName:   senderName,
		PeerOS:     offer.SenderOS,
		PeerPubKey: peer.PubKeyHex,
		PeerAddr:   peer.Addr,
		Transport:  peer.Transport,
		Files:      cleanFiles,
		SavedPaths: []string{},
		TotalBytes: totalBytes,
		State:      "pending",
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
		Trusted:    autoAccept,
	}
	if autoAccept {
		tr.State = "transferring"
	}

	var po *pendingOffer
	if !autoAccept {
		po = &pendingOffer{ch: make(chan shareReply, 1)}
		s.mu.Lock()
		s.pending[tid] = po
		s.mu.Unlock()
	}
	s.recordTransfer(tr)

	if !autoAccept {
		s.emitProgress("offer", tr)
		if s.opts.OnNotify != nil {
			s.opts.OnNotify("GoShare — Incoming Files",
				fmt.Sprintf("%s wants to send %s (%s). Click to accept or decline.",
					senderName, summarizeFiles(cleanFiles), formatBytesShort(totalBytes)),
				"goshare")
		}

		timer := time.NewTimer(s.opts.AcceptTimeout)
		var reply shareReply
		var decided bool
		select {
		case reply = <-po.ch:
			decided = true
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()

		s.mu.Lock()
		delete(s.pending, tid)
		s.mu.Unlock()

		if !decided {
			s.mu.Lock()
			tr.State = "declined"
			tr.Error = "timed out waiting for approval"
			tr.UpdatedAt = time.Now().UTC()
			s.mu.Unlock()
			_ = writeJSONFrame(st, ShareDecision{Accepted: false, Reason: "timed out"})
			s.emitProgress("declined", tr)
			return errors.New("gooutside: offer timed out")
		}
		if !reply.accept {
			s.mu.Lock()
			tr.State = "declined"
			tr.Error = "declined by user"
			tr.UpdatedAt = time.Now().UTC()
			s.mu.Unlock()
			_ = writeJSONFrame(st, ShareDecision{Accepted: false, Reason: "declined by user"})
			s.emitProgress("declined", tr)
			return nil
		}
		s.mu.Lock()
		tr.State = "transferring"
		tr.Trusted = reply.trust
		tr.UpdatedAt = time.Now().UTC()
		s.mu.Unlock()
	}

	if err := writeJSONFrame(st, ShareDecision{Accepted: true}); err != nil {
		s.failTransfer(tr, err)
		return err
	}
	s.emitProgress("progress", tr)

	var lastEmit time.Time
	saved := make([]string, 0, len(cleanFiles))
	for _, meta := range cleanFiles {
		outPath, err := saveIncomingFile(ctx, s.opts.FS, inbox, meta.Name, meta.Size, st, func(delta int64) {
			s.mu.Lock()
			tr.DoneBytes += delta
			tr.UpdatedAt = time.Now().UTC()
			s.mu.Unlock()
			if time.Since(lastEmit) >= 100*time.Millisecond {
				lastEmit = time.Now()
				s.emitProgress("progress", tr)
			}
		})
		if err != nil {
			_ = writeJSONFrame(st, ShareReceipt{OK: false, Error: err.Error()})
			s.failTransfer(tr, err)
			return err
		}
		saved = append(saved, outPath)
	}

	if err := writeJSONFrame(st, ShareReceipt{OK: true, Saved: saved}); err != nil {
		s.failTransfer(tr, err)
		return err
	}

	s.mu.Lock()
	tr.State = "completed"
	tr.DoneBytes = tr.TotalBytes
	tr.SavedPaths = saved
	tr.UpdatedAt = time.Now().UTC()
	s.mu.Unlock()
	s.emitProgress("completed", tr)

	if autoAccept && s.opts.OnNotify != nil {
		s.opts.OnNotify("GoShare — Received",
			fmt.Sprintf("Saved %s from %s", summarizeFiles(cleanFiles), senderName),
			"goshare")
	}
	return nil
}

func (s *ShareService) recordTransfer(tr *ShareTransfer) {
	s.mu.Lock()
	s.transfers = append(s.transfers, tr)
	s.transferByID[tr.ID] = tr
	if len(s.transfers) > maxTransferHistory {
		drop := s.transfers[0]
		s.transfers = s.transfers[1:]
		delete(s.transferByID, drop.ID)
	}
	s.mu.Unlock()
}

func (s *ShareService) failTransfer(tr *ShareTransfer, err error) {
	s.mu.Lock()
	tr.State = "failed"
	tr.Error = err.Error()
	tr.UpdatedAt = time.Now().UTC()
	s.mu.Unlock()
	s.emitProgress("failed", tr)
}

func (s *ShareService) emitProgress(kind string, tr *ShareTransfer) {
	s.mu.RLock()
	cp := cloneTransfer(tr)
	s.mu.RUnlock()
	s.emit(ShareEvent{Kind: kind, Transfer: &cp})
}

func cloneTransfer(tr *ShareTransfer) ShareTransfer {
	cp := *tr
	cp.Files = append([]ShareFileMeta{}, tr.Files...)
	cp.SavedPaths = append([]string{}, tr.SavedPaths...)
	return cp
}

func writeJSONFrame(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > MaxJSONFrame {
		return fmt.Errorf("gooutside: json frame %d exceeds limit", len(b))
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(b)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

func readJSONFrame(r io.Reader, out any) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n > MaxJSONFrame {
		return fmt.Errorf("gooutside: json frame %d exceeds limit", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return err
	}
	return json.Unmarshal(buf, out)
}

func newTransferID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func summarizeFiles(files []ShareFileMeta) string {
	if len(files) == 0 {
		return "0 files"
	}
	if len(files) == 1 {
		return files[0].Name
	}
	return fmt.Sprintf("%s + %d more", files[0].Name, len(files)-1)
}

func formatBytesShort(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	case n < 1024*1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	default:
		return fmt.Sprintf("%.2f GB", float64(n)/(1024*1024*1024))
	}
}
