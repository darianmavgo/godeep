package tailscale

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"runtime"
	"strings"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"

	"godeep/kernel/vfs"
)

type tsnetBackend struct {
	srv        *tsnet.Server
	lc         *local.Client
	tmpDir     string
	selfUserID tailcfg.UserID
}

func newBackend() (backend, error) {
	return &tsnetBackend{}, nil
}

// ipnStore adapts vfsStore to tailscale.com/ipn.StateStore.
type ipnStore struct {
	s *vfsStore
}

func (a ipnStore) ReadState(id ipn.StateKey) ([]byte, error) {
	b, err := a.s.Read(string(id))
	if errors.Is(err, ErrStateNotFound) {
		return nil, ipn.ErrStateNotExist
	}
	return b, err
}

func (a ipnStore) WriteState(id ipn.StateKey, bs []byte) error {
	return a.s.Write(string(id), bs)
}

func (b *tsnetBackend) Up(ctx context.Context, cfg Config, fs *vfs.NS, log io.Writer) error {
	var (
		dir string
		err error
	)
	if runtime.GOOS == "godeep" {
		dir = "/tmp/godeep-tsnet"
		err = os.MkdirAll(dir, 0o700)
	} else {
		dir, err = os.MkdirTemp("", "godeep-tsnet-*")
	}
	if err != nil {
		return err
	}
	b.tmpDir = dir

	logf := cfg.Logf
	if logf == nil {
		logf = func(format string, args ...any) {
			fmt.Fprintf(log, "tailscale: "+format+"\n", args...)
		}
	}

	b.srv = &tsnet.Server{
		Dir:        dir,
		Hostname:   cfg.Hostname,
		AuthKey:    cfg.AuthKey,
		ControlURL: cfg.ControlURL,
		Ephemeral:  cfg.Ephemeral,
		Store:      ipnStore{s: newVFSStore(fs)},
		Logf:       logf,
		UserLogf:   logf,
	}

	st, err := b.srv.Up(ctx)
	if err != nil {
		_ = b.Down()
		return err
	}
	lc, err := b.srv.LocalClient()
	if err != nil {
		_ = b.Down()
		return err
	}
	b.lc = lc
	if st != nil && st.Self != nil {
		b.selfUserID = st.Self.UserID
		if len(st.Self.TailscaleIPs) > 0 {
			fmt.Fprintf(log, "tailscale: up as %s (%s)\n", st.Self.HostName, st.Self.TailscaleIPs[0])
		}
	}
	return nil
}

func (b *tsnetBackend) Down() error {
	var err error
	if b.srv != nil {
		err = b.srv.Close()
		b.srv = nil
		b.lc = nil
	}
	if b.tmpDir != "" {
		_ = os.RemoveAll(b.tmpDir)
		b.tmpDir = ""
	}
	return err
}

func (b *tsnetBackend) Status(ctx context.Context) (Status, error) {
	if b.lc == nil {
		return Status{}, ErrNotRunning
	}
	st, err := b.lc.Status(ctx)
	if err != nil {
		return Status{}, err
	}
	out := Status{
		BackendState: st.BackendState,
		AuthURL:      st.AuthURL,
	}
	if st.CurrentTailnet != nil {
		out.TailnetName = st.CurrentTailnet.Name
		out.MagicDNSSuf = st.CurrentTailnet.MagicDNSSuffix
	}
	if st.Self != nil {
		b.selfUserID = st.Self.UserID
		out.Self = Peer{
			HostName: st.Self.HostName,
			DNSName:  st.Self.DNSName,
			IPs:      append([]netip.Addr(nil), st.Self.TailscaleIPs...),
			Online:   st.Self.Online,
			OS:       st.Self.OS,
			UserID:   int64(st.Self.UserID),
			SameUser: true,
		}
	}
	for _, p := range st.Peer {
		out.Peers = append(out.Peers, Peer{
			HostName: p.HostName,
			DNSName:  p.DNSName,
			IPs:      append([]netip.Addr(nil), p.TailscaleIPs...),
			Online:   p.Online,
			OS:       p.OS,
			UserID:   int64(p.UserID),
			SameUser: st.Self != nil && st.Self.UserID != 0 && p.UserID == st.Self.UserID,
		})
	}
	return out, nil
}

func (b *tsnetBackend) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if b.srv == nil {
		return nil, ErrNotRunning
	}
	return b.srv.Dial(ctx, network, addr)
}

func (b *tsnetBackend) Listen(ctx context.Context, network, addr string) (net.Listener, error) {
	if b.srv == nil {
		return nil, ErrNotRunning
	}
	ln, err := b.srv.Listen(network, addr)
	if err != nil {
		return nil, err
	}
	context.AfterFunc(ctx, func() { ln.Close() })
	return ln, nil
}

func (b *tsnetBackend) ListenPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	if b.srv == nil {
		return nil, ErrNotRunning
	}
	pc, err := b.srv.ListenPacket(network, addr)
	if err != nil {
		return nil, err
	}
	context.AfterFunc(ctx, func() { pc.Close() })
	return pc, nil
}

func (b *tsnetBackend) WhoIs(ctx context.Context, remoteAddr string) (WhoIsInfo, error) {
	if b.lc == nil {
		return WhoIsInfo{}, ErrNotRunning
	}
	res, err := b.lc.WhoIs(ctx, remoteAddr)
	if err != nil {
		return WhoIsInfo{}, err
	}
	var info WhoIsInfo
	if res.Node != nil {
		info.NodeName = res.Node.ComputedName
		info.DNSName = res.Node.Name
		info.Addresses = append([]netip.Prefix(nil), res.Node.Addresses...)
		info.UserID = int64(res.Node.User)
		info.SameUser = b.selfUserID != 0 && res.Node.User == b.selfUserID
	}
	if res.UserProfile != nil {
		info.LoginName = res.UserProfile.LoginName
		if info.UserID == 0 {
			info.UserID = int64(res.UserProfile.ID)
			info.SameUser = b.selfUserID != 0 && res.UserProfile.ID == b.selfUserID
		}
	}
	return info, nil
}

func (b *tsnetBackend) Ping(ctx context.Context, target string) (PingResult, error) {
	if b.lc == nil {
		return PingResult{}, ErrNotRunning
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(target))
	if err != nil {
		// Resolve peer hostname from status.
		st, serr := b.Status(ctx)
		if serr != nil {
			return PingResult{}, serr
		}
		want := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(target)), ".")
		for _, p := range st.Peers {
			dns := strings.TrimSuffix(strings.ToLower(p.DNSName), ".")
			if (strings.ToLower(p.HostName) == want || dns == want || strings.HasPrefix(dns, want+".")) && len(p.IPs) > 0 {
				ip = p.IPs[0]
				break
			}
		}
		if !ip.IsValid() {
			return PingResult{}, fmt.Errorf("tailscale ping: unknown peer %q", target)
		}
	}
	res, err := b.lc.Ping(ctx, ip, tailcfg.PingICMP)
	if err != nil {
		return PingResult{}, err
	}
	if res.Err != "" {
		return PingResult{}, errors.New(res.Err)
	}
	return PingResult{
		IP:       ip,
		NodeName: res.NodeName,
		Latency:  time.Duration(res.LatencySeconds * float64(time.Second)),
		Direct:   res.Endpoint != "",
		DERP:     res.DERPRegionCode,
	}, nil
}

func (b *tsnetBackend) IPs() (v4, v6 netip.Addr) {
	if b.srv == nil {
		return netip.Addr{}, netip.Addr{}
	}
	return b.srv.TailscaleIPs()
}
