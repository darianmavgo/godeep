//go:build godeep

package netstack

import (
	"cmp"
	"context"
	"net"
	"strings"
	"syscall"
)

// InstallStdNet registers st with GOOS=godeep's stdlib net package hooks so
// Go standard library packages (including tailscale.com/tsnet) use this stack.
func (st *Stack) InstallStdNet() {
	st.mu.Lock()
	cfg := st.cfg
	st.mu.Unlock()
	st.installStdNetLocked(cfg)
}

func (st *Stack) installStdNetLocked(cfg Config) {
	dns := make([]string, 0, len(cfg.DNS))
	for _, a := range cfg.DNS {
		if a.Is4() {
			dns = append(dns, net.JoinHostPort(a.String(), "53"))
		}
	}
	if len(dns) == 0 {
		dns = []string{"1.1.1.1:53", "8.8.8.8:53"}
	}
	net.SetDefaultNS(dns)

	net.InterfaceTableFunc = func(ifindex int) ([]net.Interface, error) {
		if ifindex != 0 && ifindex != nicID {
			return nil, nil
		}
		nic := st.device()
		if nic == nil {
			return nil, nil
		}
		mac := nic.MAC()
		mtu := nic.MTU()
		if mtu <= 0 {
			mtu = 1500
		}
		return []net.Interface{{
			Index:        nicID,
			MTU:          mtu,
			Name:         "net0",
			HardwareAddr: net.HardwareAddr(mac[:]),
			Flags:        net.FlagUp | net.FlagRunning | net.FlagBroadcast | net.FlagMulticast,
		}}, nil
	}

	net.InterfaceAddrTableFunc = func(ifi *net.Interface) ([]net.Addr, error) {
		if ifi != nil && ifi.Index != 0 && ifi.Index != nicID {
			return nil, nil
		}
		cur := st.Config()
		if !cur.Addr.IsValid() || !cur.Addr.Addr().Is4() {
			return nil, nil
		}
		a4 := cur.Addr.Addr().As4()
		return []net.Addr{
			&net.IPNet{
				IP:   net.IPv4(a4[0], a4[1], a4[2], a4[3]),
				Mask: net.CIDRMask(cur.Addr.Bits(), 32),
			},
		}, nil
	}

	net.SocketFunc = func(ctx context.Context, network string, family, sotype int, laddr, raddr net.Addr) (any, error) {
		if a := cmp.Or(raddr, laddr); family == syscall.AF_INET6 && (a == nil || !(Local{}).Has(a.String())) {
			return nil, syscall.EAFNOSUPPORT
		}
		switch sotype {
		case syscall.SOCK_STREAM:
			if raddr == nil {
				return st.Listen(context.Background(), "tcp4", stdNetAddr(laddr))
			}
			return st.Dial(ctx, "tcp4", raddr.String())
		case syscall.SOCK_DGRAM:
			if raddr == nil {
				return st.ListenPacket(context.Background(), "udp4", stdNetAddr(laddr))
			}
			return st.Dial(ctx, "udp4", raddr.String())
		default:
			return nil, syscall.ENOSYS
		}
	}
}

func stdNetAddr(a net.Addr) string {
	if a == nil {
		return ":0"
	}
	s := a.String()
	if s == "" || s == "<nil>" {
		return ":0"
	}
	if strings.HasPrefix(s, "[::]:") {
		return ":" + strings.TrimPrefix(s, "[::]:")
	}
	return s
}
