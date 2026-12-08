//go:build !godeep

package focus

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// The firewall needs what DNS says a blocked name is, not what the hosts
// file says: once the block's own section is in force every resolver
// (Go's, and macOS's when it honors the file) answers with its sinkholes,
// and the firewall would get nothing to refuse. SelfControl dodges this by
// resolving before it writes the hosts file; godeep re-plans on every apply,
// so it asks the network's DNS servers directly.

var winSiteLocalDNS = netip.MustParsePrefix("fec0::/10")

// parseDNSServerList extracts valid, usable DNS server IP addresses from a
// whitespace-, comma-, or semicolon-separated list, filtering out unspecified
// addresses and deprecated Windows IPv6 site-local DNS placeholders (fec0::/10).
func parseDNSServerList(raw string) []netip.Addr {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ',' || r == ';' || r == '\r' || r == '\n'
	})
	var out []netip.Addr
	for _, f := range fields {
		a, err := netip.ParseAddr(f)
		if err != nil {
			continue
		}
		a = a.Unmap().WithZone("")
		if !a.IsValid() || a.IsUnspecified() || winSiteLocalDNS.Contains(a) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// publicDNSServers supplement the host's configured resolvers when
// PlanFirewall runs. Public resolvers like 1.1.1.1 / 8.8.8.8 / 9.9.9.9
// frequently return different CDN edge IPs than a single router DNS cache.
var publicDNSServers = []string{"1.1.1.1:53", "8.8.8.8:53", "9.9.9.9:53"}

// mergeDNSServers returns system followed by publicDNSServers, deduplicated
// while preserving order.
func mergeDNSServers(system []string) []string {
	seen := make(map[string]struct{}, len(system)+len(publicDNSServers))
	out := make([]string, 0, len(system)+len(publicDNSServers))
	for _, list := range [][]string{system, publicDNSServers} {
		for _, srv := range list {
			srv = strings.TrimSpace(srv)
			if srv == "" {
				continue
			}
			if _, ok := seen[srv]; ok {
				continue
			}
			seen[srv] = struct{}{}
			out = append(out, srv)
		}
	}
	return out
}

// lookupDNS queries all configured servers for name's A and AAAA records and
// returns the deduplicated union of addresses received.
func lookupDNS(ctx context.Context, servers []string, name string) ([]netip.Addr, error) {
	addrs, _, err := pipelineQueryDNS(ctx, servers, name, []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA}, true)
	if len(addrs) == 0 && err != nil {
		return nil, err
	}
	return addrs, nil
}

// lookupAllDNS discovers as many live IPs for name as possible without spawning
// extra goroutines: it queries all merged system + public recursive DNS servers,
// discovers up to 4 authoritative nameservers for name's zone (cached in
// nsCache across hostnames in PlanFirewall), and queries those nameservers
// directly with RD=0 so round-robin single-IP pools (such as x.com via
// twtrdns.net) yield all rotating edges.
func lookupAllDNS(ctx context.Context, servers []string, name string, nsCache map[string][]string) ([]netip.Addr, error) {
	merged := mergeDNSServers(servers)
	var out []netip.Addr
	var lastErr error

	addrs, _, err := pipelineQueryDNS(ctx, merged, name, []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA}, true)
	if err != nil {
		lastErr = err
	}
	out = append(out, addrs...)

	if ctx.Err() == nil {
		nsAddrs := resolveAuthoritativeNS(ctx, merged, name, nsCache)
		if len(nsAddrs) > 0 {
			nsRes, _, nerr := pipelineQueryDNS(ctx, nsAddrs, name, []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA}, false)
			if nerr != nil {
				lastErr = nerr
			}
			out = append(out, nsRes...)
		}
	}

	out = dedupAddrs(out)
	if len(out) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return out, nil
}

func nsZoneForName(name string) string {
	z := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	return strings.TrimPrefix(z, "www.")
}

func resolveAuthoritativeNS(ctx context.Context, servers []string, name string, nsCache map[string][]string) []string {
	zone := nsZoneForName(name)
	if zone == "" {
		return nil
	}
	if nsCache != nil {
		if cached, ok := nsCache[zone]; ok {
			return cached
		}
	}

	nsHosts, err := queryNS(ctx, servers, zone)
	if (err != nil || len(nsHosts) == 0) && strings.Count(zone, ".") >= 2 {
		if _, parent, ok := strings.Cut(zone, "."); ok {
			if nsCache != nil {
				if cached, ok := nsCache[parent]; ok {
					nsCache[zone] = cached
					return cached
				}
			}
			nsHosts, _ = queryNS(ctx, servers, parent)
		}
	}
	if len(nsHosts) > 4 {
		nsHosts = nsHosts[:4]
	}

	var nsAddrs []string
	seenAddr := make(map[netip.Addr]struct{})
	for _, host := range nsHosts {
		if ctx.Err() != nil {
			break
		}
		as, _, qerr := pipelineQueryDNS(ctx, servers, host, []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA}, true)
		if qerr != nil && len(as) == 0 {
			continue
		}
		for _, a := range as {
			a = a.Unmap()
			if !a.IsValid() {
				continue
			}
			if _, ok := seenAddr[a]; ok {
				continue
			}
			seenAddr[a] = struct{}{}
			nsAddrs = append(nsAddrs, net.JoinHostPort(a.String(), "53"))
			if len(nsAddrs) >= 8 {
				break
			}
		}
		if len(nsAddrs) >= 8 {
			break
		}
	}
	if nsCache != nil {
		nsCache[zone] = nsAddrs
	}
	return nsAddrs
}

func queryNS(ctx context.Context, servers []string, zone string) ([]string, error) {
	_, nsHosts, err := pipelineQueryDNS(ctx, servers, zone, []dnsmessage.Type{dnsmessage.TypeNS}, true)
	return nsHosts, err
}

type dnsPacketTarget struct {
	ap  netip.AddrPort
	pkt []byte
	id  uint16
}

func pipelineQueryDNS(ctx context.Context, servers []string, name string, types []dnsmessage.Type, recursionDesired bool) ([]netip.Addr, []string, error) {
	if len(servers) == 0 || len(types) == 0 {
		return nil, nil, errors.New("no DNS server configured")
	}
	q, err := dnsmessage.NewName(strings.TrimSuffix(name, ".") + ".")
	if err != nil {
		return nil, nil, err
	}

	// Pack one template packet per query type, then stamp a fresh random ID per server.
	templates := make([][]byte, 0, len(types))
	for _, t := range types {
		msg := dnsmessage.Message{
			Header:    dnsmessage.Header{RecursionDesired: recursionDesired},
			Questions: []dnsmessage.Question{{Name: q, Type: t, Class: dnsmessage.ClassINET}},
		}
		pkt, err := msg.Pack()
		if err != nil {
			return nil, nil, err
		}
		templates = append(templates, pkt)
	}

	var v4Targets, v6Targets []dnsPacketTarget
	usedIDs := make(map[uint16]struct{}, len(servers)*len(templates))
	for _, srv := range servers {
		ap, ok := parseServerAddrPort(srv)
		if !ok {
			continue
		}
		for _, tmpl := range templates {
			id := nextDNSQueryID(usedIDs)
			pkt := make([]byte, len(tmpl))
			copy(pkt, tmpl)
			binary.BigEndian.PutUint16(pkt[:2], id)
			target := dnsPacketTarget{ap: ap, pkt: pkt, id: id}
			if ap.Addr().Is4() {
				v4Targets = append(v4Targets, target)
			} else {
				v6Targets = append(v6Targets, target)
			}
		}
	}
	if len(v4Targets) == 0 && len(v6Targets) == 0 {
		return nil, nil, errors.New("no valid DNS server address")
	}

	var allAddrs []netip.Addr
	var allNS []string
	var lastErr error
	if len(v4Targets) > 0 {
		addrs, ns, err := runDNSProtoPipeline(ctx, "udp4", v4Targets)
		if err != nil {
			lastErr = err
		}
		allAddrs = append(allAddrs, addrs...)
		allNS = append(allNS, ns...)
	}
	if len(v6Targets) > 0 && ctx.Err() == nil {
		addrs, ns, err := runDNSProtoPipeline(ctx, "udp6", v6Targets)
		if err != nil {
			lastErr = err
		}
		allAddrs = append(allAddrs, addrs...)
		allNS = append(allNS, ns...)
	}

	allAddrs = dedupAddrs(allAddrs)
	allNS = dedupStrings(allNS)
	if len(allAddrs) == 0 && len(allNS) == 0 && lastErr != nil {
		return nil, nil, lastErr
	}
	return allAddrs, allNS, nil
}

func parseServerAddrPort(srv string) (netip.AddrPort, bool) {
	if ap, err := netip.ParseAddrPort(srv); err == nil {
		return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()), true
	}
	ua, err := net.ResolveUDPAddr("udp", srv)
	if err != nil || ua == nil {
		return netip.AddrPort{}, false
	}
	addr, ok := netip.AddrFromSlice(ua.IP)
	if !ok {
		return netip.AddrPort{}, false
	}
	return netip.AddrPortFrom(addr.Unmap(), uint16(ua.Port)), true
}

func nextDNSQueryID(used map[uint16]struct{}) uint16 {
	var idb [2]byte
	for {
		rand.Read(idb[:])
		id := binary.BigEndian.Uint16(idb[:])
		if _, exists := used[id]; !exists {
			used[id] = struct{}{}
			return id
		}
	}
}

func runDNSProtoPipeline(ctx context.Context, network string, targets []dnsPacketTarget) ([]netip.Addr, []string, error) {
	var lc net.ListenConfig
	pc, err := lc.ListenPacket(ctx, network, ":0")
	if err != nil {
		return nil, nil, err
	}
	defer pc.Close()

	pending := make(map[uint16]struct{}, len(targets))
	var writeErr error
	for _, t := range targets {
		ua := net.UDPAddrFromAddrPort(t.ap)
		if _, werr := pc.WriteTo(t.pkt, ua); werr != nil {
			writeErr = werr
			continue
		}
		pending[t.id] = struct{}{}
	}
	if len(pending) == 0 {
		if writeErr != nil {
			return nil, nil, writeErr
		}
		return nil, nil, errors.New("dns: failed to send any queries")
	}

	overall := time.Now().Add(1500 * time.Millisecond)
	if dl, ok := ctx.Deadline(); ok && dl.Before(overall) {
		overall = dl
	}
	pc.SetReadDeadline(overall)

	buf := make([]byte, 4096)
	var addrs []netip.Addr
	var nsHosts []string
	var lastErr error
	tailArmed := false

	for len(pending) > 0 {
		n, _, rerr := pc.ReadFrom(buf)
		if rerr != nil {
			lastErr = rerr
			break
		}
		var p dnsmessage.Parser
		h, perr := p.Start(buf[:n])
		if perr != nil || !h.Response {
			continue
		}
		if _, ours := pending[h.ID]; !ours {
			continue
		}
		delete(pending, h.ID)

		if !tailArmed {
			tailArmed = true
			tail := time.Now().Add(400 * time.Millisecond)
			if tail.Before(overall) {
				overall = tail
				pc.SetReadDeadline(overall)
			}
		}

		if h.RCode != dnsmessage.RCodeSuccess {
			lastErr = errors.New("dns: " + h.RCode.String())
			continue
		}
		as, nss, aerr := parseDNSAnswer(&p)
		if aerr != nil {
			lastErr = aerr
		}
		addrs = append(addrs, as...)
		nsHosts = append(nsHosts, nss...)
	}
	if len(addrs) == 0 && len(nsHosts) == 0 && lastErr != nil {
		return nil, nil, lastErr
	}
	return addrs, nsHosts, nil
}

func dedupAddrs(in []netip.Addr) []netip.Addr {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[netip.Addr]struct{}, len(in))
	out := make([]netip.Addr, 0, len(in))
	for _, a := range in {
		a = a.Unmap()
		if !a.IsValid() {
			continue
		}
		if _, ok := seen[a]; ok {
			continue
		}
		seen[a] = struct{}{}
		out = append(out, a)
	}
	return out
}

func dedupStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func queryDNS(ctx context.Context, server, name string, t dnsmessage.Type) ([]netip.Addr, error) {
	addrs, _, err := pipelineQueryDNS(ctx, []string{server}, name, []dnsmessage.Type{t}, true)
	return addrs, err
}

func answerAddrs(p *dnsmessage.Parser) ([]netip.Addr, error) {
	as, _, err := parseDNSAnswer(p)
	return as, err
}

func answerNS(p *dnsmessage.Parser) ([]string, error) {
	_, nss, err := parseDNSAnswer(p)
	return nss, err
}

func parseDNSAnswer(p *dnsmessage.Parser) ([]netip.Addr, []string, error) {
	if err := p.SkipAllQuestions(); err != nil {
		return nil, nil, err
	}
	var addrs []netip.Addr
	var nsHosts []string
	for {
		h, err := p.AnswerHeader()
		if err == dnsmessage.ErrSectionDone {
			return addrs, nsHosts, nil
		}
		if err != nil {
			return addrs, nsHosts, err
		}
		switch h.Type {
		case dnsmessage.TypeA:
			r, err := p.AResource()
			if err != nil {
				return addrs, nsHosts, err
			}
			addrs = append(addrs, netip.AddrFrom4(r.A))
		case dnsmessage.TypeAAAA:
			r, err := p.AAAAResource()
			if err != nil {
				return addrs, nsHosts, err
			}
			addrs = append(addrs, netip.AddrFrom16(r.AAAA))
		case dnsmessage.TypeNS:
			r, err := p.NSResource()
			if err != nil {
				return addrs, nsHosts, err
			}
			host := strings.ToLower(strings.TrimSuffix(r.NS.String(), "."))
			if host != "" {
				nsHosts = append(nsHosts, host)
			}
		default:
			if err := p.SkipAnswer(); err != nil {
				return addrs, nsHosts, err
			}
		}
	}
}
