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

// lookupDNS asks the first nameserver that answers for name's A and AAAA
// records, following CNAMEs within the answer.
func lookupDNS(ctx context.Context, servers []string, name string) ([]netip.Addr, error) {
	var lastErr error = errors.New("no DNS server configured")
	for _, srv := range servers {
		var out []netip.Addr
		ok := false
		for _, t := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA} {
			as, err := queryDNS(ctx, srv, name, t)
			if err != nil {
				lastErr = err
				continue
			}
			ok = true
			out = append(out, as...)
		}
		if ok {
			return out, nil
		}
	}
	return nil, lastErr
}

func queryDNS(ctx context.Context, server, name string, t dnsmessage.Type) ([]netip.Addr, error) {
	q, err := dnsmessage.NewName(strings.TrimSuffix(name, ".") + ".")
	if err != nil {
		return nil, err
	}
	var idb [2]byte
	rand.Read(idb[:])
	id := binary.BigEndian.Uint16(idb[:])
	msg := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: id, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: q, Type: t, Class: dnsmessage.ClassINET}},
	}
	pkt, err := msg.Pack()
	if err != nil {
		return nil, err
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "udp", server)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	deadline := time.Now().Add(2 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	c.SetDeadline(deadline)
	if _, err := c.Write(pkt); err != nil {
		return nil, err
	}
	buf := make([]byte, 4096)
	for {
		n, err := c.Read(buf)
		if err != nil {
			return nil, err
		}
		var p dnsmessage.Parser
		h, err := p.Start(buf[:n])
		if err != nil || h.ID != id || !h.Response {
			continue // not our answer
		}
		if h.RCode != dnsmessage.RCodeSuccess {
			return nil, errors.New("dns: " + h.RCode.String())
		}
		return answerAddrs(&p)
	}
}

func answerAddrs(p *dnsmessage.Parser) ([]netip.Addr, error) {
	if err := p.SkipAllQuestions(); err != nil {
		return nil, err
	}
	var out []netip.Addr
	for {
		h, err := p.AnswerHeader()
		if err == dnsmessage.ErrSectionDone {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		switch h.Type {
		case dnsmessage.TypeA:
			r, err := p.AResource()
			if err != nil {
				return out, err
			}
			out = append(out, netip.AddrFrom4(r.A))
		case dnsmessage.TypeAAAA:
			r, err := p.AAAAResource()
			if err != nil {
				return out, err
			}
			out = append(out, netip.AddrFrom16(r.AAAA))
		default:
			if err := p.SkipAnswer(); err != nil {
				return out, err
			}
		}
	}
}
