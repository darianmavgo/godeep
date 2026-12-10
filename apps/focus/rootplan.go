package focus

import (
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"time"
)

// A block reaches the rest of the computer (system browsers, other apps)
// only with an administrator's authority: the hosts file and the firewall
// belong to root (Windows: Administrators). godeep does it itself, with
// one prompt per block (ApplySystem, system.go): it writes a RootPlan to a
// directory only this user can read, and runs its own binary elevated as
// `godeep focus-root apply PLAN` (root.go). That process checks the plan
// again, as root, with the rules below (it trusts nothing the plan says
// beyond what they allow), applies it, and leaves `godeep focus-root end`
// running as root to undo it when the block ends, whether or not the
// user's godeep is still running. The native UIs only show the result.

// RootPlan is what the elevated godeep is asked to do.
type RootPlan struct {
	// Hosts is the hosts file's new text; nil: leave the file alone.
	Hosts *string `json:"hosts,omitempty"`
	// Cleared is the hosts file without godeep's section: what the end
	// timer puts back (only if the file still holds what Hosts wrote).
	Cleared string `json:"cleared"`
	// Addrs is the addresses the firewall refuses; empty ends a block.
	Addrs []string `json:"addrs"`
	// EndsAt is when the end timer undoes the block (zero: ending now).
	EndsAt time.Time `json:"ends_at"`
}

// RootResult is what the elevated godeep reports back (PLAN.result).
type RootResult struct {
	Rules   int    `json:"rules"`   // firewall rules in force
	Enabled bool   `json:"enabled"` // the firewall is on (pf: Status Enabled)
	Note    string `json:"note,omitempty"`
	Error   string `json:"error,omitempty"`
}

// MaxRootAddrs bounds a plan's firewall list (as GoDeep.app's did).
const MaxRootAddrs = 4096

// Blocking reports whether the plan starts or keeps a block, as opposed to
// ending one.
func (p RootPlan) Blocking() bool {
	return len(p.Addrs) > 0 || (p.Hosts != nil && len(SectionNames(*p.Hosts)) > 0)
}

// CheckRootPlan is the elevated side's check of a plan against the hosts
// file as it is now. It returns the checked addresses.
func CheckRootPlan(p RootPlan, currentHosts string, now time.Time) ([]string, error) {
	addrs, err := CheckAddrs(p.Addrs)
	if err != nil {
		return nil, err
	}
	if p.Hosts != nil {
		if why := HostsRefusal(currentHosts, *p.Hosts); why != "" {
			return nil, errors.New("hosts file: " + why)
		}
		if why := HostsRefusal(*p.Hosts, p.Cleared); why != "" {
			return nil, errors.New("end-of-block hosts file: " + why)
		}
	} else if why := HostsRefusal(currentHosts, p.Cleared); why != "" {
		return nil, errors.New("end-of-block hosts file: " + why)
	}
	if p.Blocking() && !p.EndsAt.After(now) {
		return nil, errors.New("the block has already ended")
	}
	return addrs, nil
}

// CheckAddrs returns addrs canonical, sorted and distinct, or an error
// naming the first that is not a public unicast address (blocking
// loopback, private, link-local, CGNAT, site-local, multicast or
// unspecified addresses cuts the computer off from itself or its network).
func CheckAddrs(addrs []string) ([]string, error) {
	if len(addrs) > MaxRootAddrs {
		return nil, fmt.Errorf("too many addresses (%d > %d)", len(addrs), MaxRootAddrs)
	}
	seen := map[netip.Addr]bool{}
	var out []netip.Addr
	for _, s := range addrs {
		a, err := netip.ParseAddr(strings.TrimSpace(s))
		if err != nil || a.Zone() != "" {
			return nil, fmt.Errorf("bad address: %q", s)
		}
		a = a.Unmap()
		if a.IsLoopback() || a.IsUnspecified() || a.IsPrivate() || cgnatPrefix.Contains(a) || siteLocalV6Prefix.Contains(a) ||
			a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsInterfaceLocalMulticast() || a.IsLinkLocalMulticast() ||
			(a.Is4() && a.As4()[0] == 0) {
			return nil, fmt.Errorf("not a public address: %s", s)
		}
		if !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Less(out[j]) })
	ss := make([]string, len(out))
	for i, a := range out {
		ss[i] = a.String()
	}
	return ss, nil
}

// hostsSinkholes are the addresses a line in godeep's section may point
// at: loopback (what godeep writes) or unspecified (an older section).
var hostsSinkholes = map[string]bool{"127.0.0.1": true, "::1": true, "0.0.0.0": true, "::": true}

// HostsRefusal is "" when proposed may be written over current, else why
// not: the two may differ only inside godeep's section, which may hold
// only comments and "SINKHOLE name" lines for names other than localhost.
// So a plan can never use root's authority to rewrite the rest of the file.
func HostsRefusal(current, proposed string) string {
	next := hostsLines(proposed)
	opens := 0
	for _, l := range next {
		if strings.TrimSpace(l) == MarkBegin {
			opens++
		}
	}
	if opens > 1 {
		return "more than one godeep section"
	}
	sec, ok := hostsSection(next)
	if !ok {
		return "godeep's section is not closed"
	}
	for _, l := range sec {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		f := strings.Fields(t)
		if len(f) != 2 || !hostsSinkholes[f[0]] || !isHostName(f[1]) {
			return "unexpected line in godeep's section: " + t
		}
		if n := strings.ToLower(f[1]); n == "localhost" || strings.HasSuffix(n, ".localhost") || n == "broadcasthost" {
			return "refusing to block " + f[1]
		}
	}
	if !equalLines(trimTail(hostsStrip(hostsLines(current))), trimTail(hostsStrip(next))) {
		return "the change touches lines outside godeep's section"
	}
	return ""
}

func hostsLines(s string) []string {
	ls := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	if len(ls) > 0 && ls[len(ls)-1] == "" {
		ls = ls[:len(ls)-1]
	}
	return ls
}

// hostsSection is the lines between the markers; ok is false when a
// section is opened and never closed.
func hostsSection(ls []string) (out []string, ok bool) {
	inside := false
	for _, l := range ls {
		t := strings.TrimSpace(l)
		switch {
		case t == MarkBegin:
			inside = true
		case inside && t == MarkEnd:
			inside = false
		case inside:
			out = append(out, l)
		}
	}
	return out, !inside
}

func hostsStrip(ls []string) []string {
	inside := false
	var out []string
	for _, l := range ls {
		t := strings.TrimSpace(l)
		if t == MarkBegin {
			inside = true
			continue
		}
		if inside {
			if t == MarkEnd {
				inside = false
			}
			continue
		}
		out = append(out, l)
	}
	return out
}

func trimTail(ls []string) []string {
	for len(ls) > 0 && strings.TrimSpace(ls[len(ls)-1]) == "" {
		ls = ls[:len(ls)-1]
	}
	return ls
}

func equalLines(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func isHostName(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// FirewallChunks splits checked addresses by family into groups of at most
// max, one Windows Defender Firewall rule each (a rule's address list has
// a length limit).
func FirewallChunks(addrs []string, max int) (chunks [][]string, families []string) {
	var v4, v6 []string
	for _, a := range addrs {
		if strings.Contains(a, ":") {
			v6 = append(v6, a)
		} else {
			v4 = append(v4, a)
		}
	}
	for _, g := range []struct {
		fam string
		as  []string
	}{{"IPv4", v4}, {"IPv6", v6}} {
		for i := 0; i < len(g.as); i += max {
			j := min(i+max, len(g.as))
			chunks = append(chunks, g.as[i:j])
			families = append(families, g.fam)
		}
	}
	return chunks, families
}
