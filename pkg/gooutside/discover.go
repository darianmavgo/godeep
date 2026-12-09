package gooutside

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"time"

	"godeep/kernel/cap"
)

const (
	DiscoveryPort = 5645
	BeaconMagic   = "gooutside-peer/1"
	ProbeMagic    = "gooutside-probe/1"
	peerTTL       = 12 * time.Second
)

// discoveryGroup is an IPv4 Local Scope group (RFC 2365, 239.255.0.0/16).
// Several listeners can share DiscoveryPort. Linux then hands a unicast or
// a broadcast to only one of them, which drops the other peer on a single
// machine. A group joined by every socket is delivered to all of them.
var discoveryGroup = net.IPv4(239, 255, 56, 45).To4()

// Beacon is the LAN UDP presence packet announced by GoOutside / GoShare peers.
type Beacon struct {
	Magic       string `json:"magic"`
	ID          string `json:"id"`
	PubKey      string `json:"pub_key"`
	Name        string `json:"name"`
	OS          string `json:"os"`
	Port        int    `json:"port"`
	TailscaleIP string `json:"tailscale_ip,omitempty"`
}

// PeerRecord is a discovered GoOutside/GoShare peer (from LAN beacon, Tailscale tailnet, or both).
type PeerRecord struct {
	ID           string    `json:"id"`
	PubKey       string    `json:"pub_key,omitempty"`
	Name         string    `json:"name"`
	OS           string    `json:"os"`
	Addr         string    `json:"addr"`
	Port         int       `json:"port"`
	Transport    string    `json:"transport"` // "tailscale-quic" or "lan-quic"
	TailscaleDNS string    `json:"tailscale_dns,omitempty"`
	OnTailnet    bool      `json:"on_tailnet"`
	SameUser     bool      `json:"same_user"`
	Online       bool      `json:"online"`
	Trusted      bool      `json:"trusted"`
	LastSeen     time.Time `json:"last_seen"`
}

func runDiscovery(
	ctx context.Context,
	netCap cap.Net,
	spawn SpawnFunc,
	port int,
	selfBeacon func() Beacon,
	onBeacon func(b Beacon, from *net.UDPAddr),
	probeCh <-chan struct{},
	logf func(string, ...any),
) {
	if port < 0 {
		return
	}
	if port == 0 {
		port = DiscoveryPort
	}
	pc, err := listenDiscoveryUDP(ctx, netCap, port)
	if err != nil {
		if logf != nil {
			logf("gooutside/discover: listen udp :%d: %v", port, err)
		}
		return
	}
	joinDiscoveryGroup(pc)
	defer pc.Close()

	stop := context.AfterFunc(ctx, func() { _ = pc.Close() })
	defer stop()

	sendBeacon := func() {
		b := selfBeacon()
		if b.Port <= 0 {
			return
		}
		raw, err := json.Marshal(b)
		if err != nil {
			return
		}
		writeAnnounce(pc, port, raw)
	}

	sendProbe := func() {
		raw, _ := json.Marshal(Beacon{Magic: ProbeMagic, ID: selfBeacon().ID})
		writeAnnounce(pc, port, raw)
	}

	if spawn == nil {
		spawn = defaultSpawn
	}

	recvDone := make(chan struct{})
	if !spawn(func(_ context.Context) {
		defer close(recvDone)
		buf := make([]byte, 4096)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var b Beacon
			if json.Unmarshal(buf[:n], &b) != nil {
				continue
			}
			ua, ok := from.(*net.UDPAddr)
			if !ok || ua.IP == nil {
				continue
			}
			if b.Magic == ProbeMagic {
				if b.ID != selfBeacon().ID {
					raw, err := json.Marshal(selfBeacon())
					if err == nil {
						_, _ = pc.WriteTo(raw, ua)
					}
				}
				continue
			}
			if b.Magic == BeaconMagic && b.ID != "" && b.ID != selfBeacon().ID && b.Port > 0 {
				onBeacon(b, ua)
			}
		}
	}) {
		return
	}

	sendProbe()
	sendBeacon()

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			<-recvDone
			return
		case <-recvDone:
			return
		case <-probeCh:
			sendProbe()
			sendBeacon()
		case <-ticker.C:
			sendBeacon()
		}
	}
}

func writeAnnounce(pc net.PacketConn, port int, raw []byte) {
	for _, dst := range broadcastTargets(port) {
		_, _ = pc.WriteTo(raw, dst)
	}
	sendMulticast(pc, port, raw)
}

func ipv4IfaceAddrs() []net.IP {
	seen := map[string]bool{}
	var out []net.IP
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipn.IP.To4()
			if ip4 == nil {
				continue
			}
			s := ip4.String()
			if seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, ip4)
		}
	}
	if !seen["127.0.0.1"] {
		out = append(out, net.IPv4(127, 0, 0, 1).To4())
	}
	return out
}

func broadcastTargets(port int) []*net.UDPAddr {
	seen := map[string]bool{}
	var out []*net.UDPAddr
	add := func(ip net.IP) {
		ip4 := ip.To4()
		if ip4 == nil {
			return
		}
		s := ip4.String()
		if seen[s] {
			return
		}
		seen[s] = true
		out = append(out, &net.UDPAddr{IP: ip4, Port: port})
	}

	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipn.IP.To4()
			if ip4 == nil || len(ipn.Mask) != 4 {
				continue
			}
			bcast := make(net.IP, 4)
			for i := 0; i < 4; i++ {
				bcast[i] = ip4[i] | ^ipn.Mask[i]
			}
			add(bcast)
		}
	}
	add(net.IPv4bcast)
	add(net.IPv4(127, 0, 0, 1))
	return out
}

func formatListenPortAddr(port int) string {
	return fmt.Sprintf("0.0.0.0:%d", port)
}

func peerDisplayMatch(p PeerRecord, target string) bool {
	q := strings.ToLower(strings.TrimSpace(target))
	if q == "" {
		return false
	}
	if strings.EqualFold(p.ID, q) || strings.EqualFold(p.Name, q) || strings.EqualFold(p.Addr, q) {
		return true
	}
	if p.TailscaleDNS != "" {
		dns := strings.ToLower(strings.TrimSuffix(p.TailscaleDNS, "."))
		first, _, _ := strings.Cut(dns, ".")
		if dns == q || (first != "" && first == q) {
			return true
		}
	}
	if p.PubKey != "" && strings.HasPrefix(strings.ToLower(p.PubKey), q) && len(q) >= 8 {
		return true
	}
	return false
}
