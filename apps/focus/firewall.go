package focus

import (
	"net/netip"
	"sort"
	"strings"
)

// The firewall half of a block, copied from SelfControl
// (github.com/SelfControlApp/selfcontrol, Block Management/BlockManager.m
// and PacketFilter.m): a hosts file alone doesn't hold on macOS, whose
// resolver answers blocked names from DNS anyway (2026-12-07: x.com kept
// resolving to 172.66.0.227 with it in /etc/hosts), and a browser with
// its own DNS (DNS over HTTPS) skips the file everywhere. So when a block
// starts each blocked name is resolved to its addresses, A and AAAA, and
// pf refuses outgoing TCP and UDP (QUIC) to them until the block ends.
//
// godeep's rules live in a sub-anchor of the com.apple anchor that
// macOS's /etc/pf.conf already loads, so pf.conf is never edited (unlike
// SelfControl, which appends its own anchor to it).

// PFAnchor is the pf anchor holding the block's rules on macOS.
const PFAnchor = "com.apple/250.godeep.focus"

// FirewallExempt reports whether name is kept out of the firewall: sites
// served from Google's shared front ends, whose addresses also serve
// Search, Gmail and Docs. SelfControl skips Google domains the same way
// (googleTesterPredicate); these names rely on the hosts file alone.
func FirewallExempt(name string) bool {
	name = strings.TrimSuffix(strings.ToLower(name), ".")
	for _, d := range []string{"google.com", "youtube.com", "youtu.be", "googlevideo.com", "ytimg.com", "gstatic.com", "googleapis.com", "gmail.com"} {
		if name == d || strings.HasSuffix(name, "."+d) {
			return true
		}
	}
	return false
}

// FirewallNames is the blocked names to resolve for the firewall: the
// hosts file's names less the exempt ones, and the exempt ones apart.
func FirewallNames(p Policy) (names, exempt []string) {
	for _, n := range HostNames(p) {
		if FirewallExempt(n) {
			exempt = append(exempt, n)
		} else {
			names = append(names, n)
		}
	}
	return names, exempt
}

// FirewallAddrs is the sorted, distinct addresses pf should refuse:
// the policy's own address entries and the resolved ones, less any that
// would cut this computer off from itself or its network (loopback,
// unspecified, private, CGNAT, link-local, site-local, multicast): a hosts-file
// sinkhole coming back from the resolver is one of those.
var (
	cgnatPrefix       = netip.MustParsePrefix("100.64.0.0/10")
	siteLocalV6Prefix = netip.MustParsePrefix("fec0::/10")
)

func FirewallAddrs(p Policy, resolved []netip.Addr) []string {
	all := append([]netip.Addr(nil), resolved...)
	for _, s := range AddressBlocks(p) {
		if a, err := netip.ParseAddr(s); err == nil {
			all = append(all, a)
		}
	}
	seen := map[netip.Addr]bool{}
	var out []netip.Addr
	for _, a := range all {
		a = a.Unmap().WithZone("")
		if !a.IsValid() || a.IsLoopback() || a.IsUnspecified() || a.IsPrivate() ||
			cgnatPrefix.Contains(a) || siteLocalV6Prefix.Contains(a) ||
			a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsInterfaceLocalMulticast() || seen[a] {
			continue
		}
		seen[a] = true
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Less(out[j]) })
	ss := make([]string, len(out))
	for i, a := range out {
		ss[i] = a.String()
	}
	return ss
}

// PFRules is the anchor's text for addrs: one table and one rule.
// "block return" answers at once (a TCP reset, ICMP unreachable) so a
// browser fails fast instead of hanging. The elevated side (root_darwin.go)
// loads it from addresses it has checked (CheckAddrs).
func PFRules(addrs []string) string {
	if len(addrs) == 0 {
		return ""
	}
	return "table <godeep_focus> const { " + strings.Join(addrs, ", ") + " }\n" +
		"block return out quick proto { tcp, udp } from any to <godeep_focus>\n"
}

// NFTTable is the inet table holding the block on Linux. It is godeep's
// own table, so firewalld and ufw are left alone.
const NFTTable = "godeep_focus"

// NFTRules is the nft script that replaces NFTTable with rules refusing
// outgoing TCP and UDP to addrs. An empty list is empty: the caller
// deletes the table. reject answers at once (a TCP reset, ICMP
// unreachable), the same idea as pf's "block return". The chain runs
// ahead of a normal filter chain so a later accept cannot let the
// packet through.
func NFTRules(addrs []string) string {
	if len(addrs) == 0 {
		return ""
	}
	var v4, v6 []string
	for _, a := range addrs {
		if strings.Contains(a, ":") {
			v6 = append(v6, a)
		} else {
			v4 = append(v4, a)
		}
	}
	var b strings.Builder
	// Create the table if this is the first block, drop it, then write
	// the new one. One `nft -f` is atomic either way.
	b.WriteString("table inet " + NFTTable + "\n")
	b.WriteString("delete table inet " + NFTTable + "\n")
	b.WriteString("table inet " + NFTTable + " {\n")
	writeNFTSet(&b, "block4", "ipv4_addr", v4)
	writeNFTSet(&b, "block6", "ipv6_addr", v6)
	b.WriteString("\tchain output {\n")
	b.WriteString("\t\ttype filter hook output priority filter - 10; policy accept;\n")
	if len(v4) > 0 {
		b.WriteString("\t\tip daddr @block4 meta l4proto tcp reject with tcp reset\n")
		b.WriteString("\t\tip daddr @block4 meta l4proto udp reject\n")
	}
	if len(v6) > 0 {
		b.WriteString("\t\tip6 daddr @block6 meta l4proto tcp reject with tcp reset\n")
		b.WriteString("\t\tip6 daddr @block6 meta l4proto udp reject\n")
	}
	b.WriteString("\t}\n}\n")
	return b.String()
}

func writeNFTSet(b *strings.Builder, name, typ string, elems []string) {
	if len(elems) == 0 {
		return
	}
	b.WriteString("\tset ")
	b.WriteString(name)
	b.WriteString(" {\n\t\ttype ")
	b.WriteString(typ)
	b.WriteString("\n\t\telements = { ")
	b.WriteString(strings.Join(elems, ", "))
	b.WriteString(" }\n\t}\n")
}
