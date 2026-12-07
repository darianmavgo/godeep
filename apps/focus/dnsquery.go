//go:build !godeep

package focus

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// The firewall needs what DNS says a blocked name is, not what the hosts
// file says: once the block's own section is in force every resolver
// (Go's, and macOS's when it honors the file) answers with its sinkholes,
// and pf would get nothing to refuse. SelfControl dodges this by resolving
// before it writes /etc/hosts; godeep re-plans on every apply, so it asks
// the network's DNS servers directly.

// dnsServers reads the nameservers from resolv.conf (macOS keeps
// /etc/resolv.conf in step with the current network).
func dnsServers() []string {
	f, err := os.Open("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) >= 2 && fs[0] == "nameserver" {
			if a, err := netip.ParseAddr(fs[1]); err == nil {
				out = append(out, netip.AddrPortFrom(a, 53).String())
			}
		}
	}
	return out
}

// lookupDNS asks the first nameserver that answers for name's A and AAAA
// records, following CNAMEs within the answer.
func lookupDNS(ctx context.Context, servers []string, name string) ([]netip.Addr, error) {
	var lastErr error = errors.New("no DNS server in /etc/resolv.conf")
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
