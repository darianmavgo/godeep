package sh

import (
	"context"
	"net"
	"sort"
	"strings"
	"time"

	"godeep/kernel/dev"
	"godeep/kernel/netdev"
	"godeep/pkg/gooutside"
)

// localIface describes one network interface shown in Local Network views.
type localIface struct {
	Name    string
	Kind    string
	State   string
	Addr    string
	MAC     string
	Details string
}

// localNetInfo is a unified snapshot of the local network (netstack on bare
// metal/Parallels, or real host interfaces on hosted builds) plus optional
// discovered LAN peers from GoShare.
type localNetInfo struct {
	Name       string
	Up         bool
	Addr       string // e.g. "192.168.4.200/24"
	IP         string // CIDR stripped, e.g. "192.168.4.200"
	Router     string
	DNS        string
	Source     string
	NetWhy     string
	CanRenew   bool
	Interfaces []localIface
	LANPeers   []gooutside.PeerRecord
}

type dhcpRenewer interface {
	RenewDHCP() error
	Manual() bool
}

// stripCIDR drops any "/NN" suffix from an address string.
func stripCIDR(s string) string {
	s = strings.TrimSpace(s)
	if ip, _, ok := strings.Cut(s, "/"); ok {
		return ip
	}
	return s
}

func readLocalNetwork(ctx context.Context, env Env, includePeers bool) localNetInfo {
	var info localNetInfo
	info.Name = netName(env)
	if info.Name == wired {
		info.Name = "Wired"
	}

	seen := map[string]bool{}
	if n, err := netStackNow(ctx, env); err == nil {
		c := n.Config()
		if c.Addr.IsValid() {
			info.Addr = c.Addr.String()
			info.IP = stripCIDR(info.Addr)
			info.Up = true
		}
		if c.Gateway.IsValid() {
			info.Router = c.Gateway.String()
		}
		info.DNS = joinAddrs(c.DNS)
		info.Source = n.Source()
		if r, ok := n.(dhcpRenewer); ok {
			info.CanRenew = !r.Manual()
		}
		if l, ok := n.(dev.Lister); ok {
			for _, line := range l.Devices() {
				info.Interfaces = append(info.Interfaces, localIface{
					Name:    "eth0",
					Kind:    "netstack",
					State:   boolState(info.Up),
					Addr:    info.Addr,
					Details: line,
				})
				seen["eth0"] = true
			}
		}
	} else {
		info.NetWhy = strings.TrimSpace(err.Error())
	}

	if env.Dev != nil {
		for _, s := range env.Dev.List() {
			if s.Service == nil {
				continue
			}
			nic, ok := s.Service.(netdev.NIC)
			if !ok {
				continue
			}
			kind := "ethernet"
			state := string(s.State)
			if l, ok := nic.(netdev.Link); ok {
				if l.LinkUp() {
					state = "up"
				} else {
					state = "down"
				}
			}
			details := ""
			if w, ok := s.Service.(wifiSnapper); ok {
				kind = "wi-fi"
				snap := w.Snapshot()
				if snap.Associated && snap.SSID != "" {
					details = "SSID " + printable(snap.SSID)
					state = "up"
				} else if snap.State != "" {
					details = snap.State
				}
			}
			mac := nic.MAC()
			macStr := ""
			if mac != ([6]byte{}) {
				macStr = net.HardwareAddr(mac[:]).String()
			}
			if seen[s.Name] {
				continue
			}
			seen[s.Name] = true
			info.Interfaces = append(info.Interfaces, localIface{
				Name:    s.Name,
				Kind:    kind,
				State:   state,
				MAC:     macStr,
				Details: details,
			})
		}
	}

	if info.NetWhy != "" {
		hostIfs := hostLocalInterfaces()
		for _, h := range hostIfs {
			if seen[h.Name] {
				continue
			}
			seen[h.Name] = true
			info.Interfaces = append(info.Interfaces, h)
			if !info.Up && h.State == "up" && h.Addr != "" {
				for _, tok := range strings.Split(h.Addr, ", ") {
					ip := stripCIDR(tok)
					if parsed := net.ParseIP(ip); parsed != nil && parsed.To4() != nil && !parsed.IsLoopback() {
						info.Addr = tok
						info.IP = ip
						info.Up = true
						if info.Source == "" {
							info.Source = "host OS"
						}
						if info.Name == "Wired" {
							info.Name = h.Name
						}
						break
					}
				}
			}
		}
	}

	if includePeers && env.GoShare != nil {
		pctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
		st := env.GoShare.Status(pctx)
		cancel()
		for _, p := range st.Peers {
			if p.Transport == "lan-quic" || !p.OnTailnet {
				info.LANPeers = append(info.LANPeers, p)
			}
		}
		sort.Slice(info.LANPeers, func(i, j int) bool {
			return strings.ToLower(info.LANPeers[i].Name) < strings.ToLower(info.LANPeers[j].Name)
		})
	}
	return info
}

func boolState(up bool) string {
	if up {
		return "up"
	}
	return "down"
}
