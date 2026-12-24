package webrtc

import (
	"net"
	"net/netip"
	"strings"
	"sync"

	"github.com/google/uuid"
	pion "github.com/pion/webrtc/v4"
)

// names are the names in the candidates of this process's connections, with the
// addresses they stand for. Connections here find each other by them without
// asking the network, which isn't possible everywhere: port 5353 may be taken,
// and the stack of godeep has no multicast. Another machine gets such a name
// from mDNS if that works, and otherwise is found once it sends something.
var names = struct {
	sync.Mutex
	of map[string]madeName
}{of: map[string]madeName{}}

type madeName struct {
	peer *peerEntry
	addr netip.Addr // not valid: any address of this machine
}

func newName() string { return uuid.NewString() + ".local" }

// nameFor is the name of addr in what the page sees of e.
func (e *peerEntry) nameFor(addr netip.Addr) string {
	names.Lock()
	defer names.Unlock()
	for n, m := range names.of {
		if m.peer == e && m.addr == addr {
			return n
		}
	}
	n := newName()
	if !e.gone {
		names.of[n] = madeName{e, addr}
	}
	return n
}

// forget drops the names of e, which has closed.
func (e *peerEntry) forget() {
	names.Lock()
	defer names.Unlock()
	e.gone = true
	for n, m := range names.of {
		if m.peer == e {
			delete(names.of, n)
		}
	}
}

// addressesOf are the addresses that name stands for if it was made here.
func addressesOf(name string) (out []netip.Addr, made bool) {
	names.Lock()
	m, made := names.of[strings.ToLower(name)]
	names.Unlock()
	if !made {
		return nil, false
	}
	if m.addr.IsValid() {
		return []netip.Addr{m.addr}, true
	}
	return ownAddresses(), true
}

func ownAddresses() (out []netip.Addr) {
	all, _ := net.InterfaceAddrs()
	for _, a := range all {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok && !ip.IsLoopback() {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out
}

// reveal is the candidate c with the addresses for a name that was made here:
// more than one candidate if the name stands for more.
func reveal(c string) []string {
	w := strings.Fields(c)
	if len(w) < 6 {
		return []string{c}
	}
	at, made := addressesOf(w[4])
	if !made {
		return []string{c}
	}
	var out []string
	for _, a := range at {
		w[4] = a.String()
		out = append(out, strings.Join(w, " "))
	}
	return out
}

// revealAll is reveal for the candidates of a description.
func revealAll(sdp string) string {
	var b strings.Builder
	for line := range strings.Lines(sdp) {
		text := strings.TrimRight(line, "\r\n")
		if !strings.HasPrefix(text, "a=candidate:") {
			b.WriteString(line)
			continue
		}
		for _, c := range reveal(text[len("a="):]) {
			b.WriteString("a=" + c + line[len(text):])
		}
	}
	return b.String()
}

// hideStats takes the addresses out of a report that no candidate tells the
// page: this machine's, and one that the other side never named.
func hideStats(r pion.StatsReport) pion.StatsReport {
	own := ownAddresses()
	for id, s := range r {
		c, ok := s.(pion.ICECandidateStats)
		if !ok {
			continue
		}
		ip, err := netip.ParseAddr(c.IP)
		switch {
		case c.CandidateType == pion.ICECandidateTypeHost && c.Type == pion.StatsTypeLocalCandidate,
			c.CandidateType == pion.ICECandidateTypePrflx,
			err == nil && c.Type == pion.StatsTypeRemoteCandidate && has(own, ip.Unmap()):
			c.IP = ""
			r[id] = c
		}
	}
	return r
}

func has(all []netip.Addr, a netip.Addr) bool {
	for _, b := range all {
		if a == b {
			return true
		}
	}
	return false
}
