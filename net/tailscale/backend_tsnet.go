//go:build !godeep

package tailscale

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"

	"godeep/kernel/vfs"
)

type tsnetBackend struct {
	srv    *tsnet.Server
	lc     *local.Client
	tmpDir string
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
	dir, err := os.MkdirTemp("", "godeep-tsnet-*")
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

	if st != nil && st.Self != nil && len(st.Self.TailscaleIPs) > 0 {
		fmt.Fprintf(log, "tailscale: up as %s (%s)\n", st.Self.HostName, st.Self.TailscaleIPs[0])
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
		out.MagicDNSSuf = st.CurrentTailnet.MagicDNSSuffix
	}
	if st.Self != nil {
		out.Self = Peer{
			HostName: st.Self.HostName,
			DNSName:  st.Self.DNSName,
			IPs:      append([]netip.Addr(nil), st.Self.TailscaleIPs...),
			Online:   st.Self.Online,
			OS:       st.Self.OS,
		}
	}
	for _, p := range st.Peer {
		out.Peers = append(out.Peers, Peer{
			HostName: p.HostName,
			DNSName:  p.DNSName,
			IPs:      append([]netip.Addr(nil), p.TailscaleIPs...),
			Online:   p.Online,
			OS:       p.OS,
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
	return b.srv.Listen(network, addr)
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
