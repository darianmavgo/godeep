package webrtc

import (
	"net/netip"
	"slices"
	"strings"
)

// A page learns this machine's addresses from no candidate, as in Chromium: a
// host candidate has a name made up for the connection (mDNS), and one that a
// STUN or TURN server gave doesn't say which address it is for.

// hideAddress is the candidate c as a page may see it. A host candidate has an
// address where mDNS doesn't work; it gets a name from nameOf.
func hideAddress(c string, nameOf func(netip.Addr) string) string {
	w := strings.Fields(c)
	at := slices.Index(w, "typ")
	if at < 5 || at+1 >= len(w) {
		return c // "" ends them
	}
	if w[at+1] == "host" {
		if a, err := netip.ParseAddr(w[4]); err == nil {
			w[4] = nameOf(a.Unmap())
			return strings.Join(w, " ")
		}
		return c
	}
	for i := at + 2; i+1 < len(w); i += 2 {
		switch w[i] {
		case "raddr":
			if strings.Contains(w[i+1], ":") {
				w[i+1] = "::"
			} else {
				w[i+1] = "0.0.0.0"
			}
		case "rport":
			w[i+1] = "0"
		}
	}
	return strings.Join(w, " ")
}

// hideAddresses is hideAddress for the candidates of a description.
func hideAddresses(sdp string, nameOf func(netip.Addr) string) string {
	var b strings.Builder
	for line := range strings.Lines(sdp) {
		if text := strings.TrimRight(line, "\r\n"); strings.HasPrefix(text, "a=candidate:") {
			line = "a=" + hideAddress(strings.TrimPrefix(text, "a="), nameOf) + line[len(text):]
		}
		b.WriteString(line)
	}
	return b.String()
}

// hide is sdp for the page. The connection wants its own words back, see whole.
func (m *Manager) hide(pcID int, sdp string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.peers[pcID]
	if e == nil {
		return ""
	}
	e.said, e.meant = hideAddresses(sdp, e.nameFor), sdp
	return e.said
}

func (m *Manager) whole(pcID int, sdp string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.peers[pcID]; e != nil && e.said == sdp && sdp != "" {
		return e.meant
	}
	return sdp
}
